/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

const (
	// How often to poll the vault for newly-committed transactions
	checkVaultFrequency   = 1 * time.Second
	defaultEventQueueSize = 1000
)

type Logger interface {
	Debugf(template string, args ...any)
	DebugfContext(ctx context.Context, template string, args ...any)
	Infof(template string, args ...any)
	Warnf(template string, args ...any)
	Errorf(template string, args ...any)
}

// FinalityManager manages events for the commit pipeline.
// It consists of a central queue of events.
// The queue is fed by multiple sources.
// A single thread reads from this queue and invokes the listeners in a blocking way
type FinalityManager struct {
	listenerManager   ListenerManager
	logger            Logger
	eventQueue        chan queuedEvent
	vault             Vault
	postStatuses      sets.Set[driver.ValidationCode]
	tracer            trace.Tracer
	eventQueueWorkers int
}

func NewFinalityManager(listenerManager ListenerManager, logger Logger, vault Vault, tracerProvider tracing.Provider, eventQueueWorkers int, statuses ...driver.ValidationCode) *FinalityManager {
	return &FinalityManager{
		listenerManager:   listenerManager,
		logger:            logger,
		eventQueue:        make(chan queuedEvent, defaultEventQueueSize),
		vault:             vault,
		postStatuses:      sets.New(statuses...),
		tracer:            tracerProvider.Tracer("finality_manager", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
		eventQueueWorkers: eventQueueWorkers,
	}
}

func (m *FinalityManager) AddListener(txID driver.TxID, toAdd driver.FinalityListener) error {
	return m.listenerManager.AddListener(txID, toAdd)
}

func (m *FinalityManager) RemoveListener(txID driver.TxID, toRemove driver.FinalityListener) {
	m.listenerManager.RemoveListener(txID, toRemove)
}

// queuedEvent is a finality event waiting in the queue, with the context of the commit that
// produced it.
type queuedEvent struct {
	ctx   context.Context
	event FinalityEvent
}

// Post queues event for its listeners, who are notified under ctx.
func (m *FinalityManager) Post(ctx context.Context, event FinalityEvent) {
	m.eventQueue <- queuedEvent{ctx: ctx, event: event}
}

func (m *FinalityManager) Run(ctx context.Context) {
	for i := 0; i < m.eventQueueWorkers; i++ {
		go m.runEventQueue(ctx)
	}
	go m.runStatusListener(ctx)
}

func (m *FinalityManager) runEventQueue(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case q := <-m.eventQueue:
			m.listenerManager.InvokeListeners(q.ctx, q.event) //nolint:contextcheck // q.ctx is the context of the commit that produced the event, carried across the queue
		}
	}
}

func (m *FinalityManager) runStatusListener(ctx context.Context) {
	ticker := time.NewTicker(checkVaultFrequency)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			txIDs := m.listenerManager.TxIDs()
			if len(txIDs) == 0 {
				m.logger.Debugf("no transactions to check vault status")
				break
			}

			newCtx, span := m.tracer.Start(ctx, "committer_status_listener")
			m.logger.DebugfContext(ctx, "check vault status for [%d] transactions", len(txIDs))
			statuses, err := m.vault.Statuses(newCtx, txIDs...)
			if err != nil {
				m.logger.Errorf("error fetching statuses: %s", err.Error())
				span.RecordError(err)
				span.End()
				continue
			}
			m.logger.DebugfContext(ctx, "got vault status for [%d] transactions, post event...", len(txIDs))
			span.AddEvent("post_events")
			for _, status := range statuses {
				// check txID status, if it is valid or invalid, post an event
				if m.postStatuses.Contains(status.ValidationCode) {
					// post the event
					m.Post(newCtx, FinalityEvent{
						TxID:              status.TxID,
						ValidationCode:    status.ValidationCode,
						ValidationMessage: status.Message,
					})
				}
			}
			span.End()
		}
	}
}
