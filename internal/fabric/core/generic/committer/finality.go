/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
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

type Vault interface {
	Statuses(ctx context.Context, ids ...fdriver.TxID) ([]fdriver.TxValidationStatus, error)
}

// FinalityManager manages events for the commit pipeline.
// It consists of a central queue of events.
// The queue is fed by multiple sources.
// A single thread reads from this queue and invokes the listeners in a blocking way
type FinalityManager struct {
	listenerManager   fdriver.ListenerManager
	logger            Logger
	eventQueue        chan queuedEvent
	vault             Vault
	postStatuses      sets.Set[fdriver.ValidationCode]
	tracer            trace.Tracer
	eventQueueWorkers int
}

func NewFinalityManager(listenerManager fdriver.ListenerManager, logger Logger, vault Vault, tracerProvider tracing.Provider, eventQueueWorkers int, statuses ...fdriver.ValidationCode) *FinalityManager {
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

func (c *FinalityManager) AddListener(txID fdriver.TxID, toAdd fdriver.FinalityListener) error {
	return c.listenerManager.AddListener(txID, toAdd)
}

func (c *FinalityManager) RemoveListener(txID fdriver.TxID, toRemove fdriver.FinalityListener) {
	c.listenerManager.RemoveListener(txID, toRemove)
}

// queuedEvent is a finality event waiting in the queue, with the context of the commit that
// produced it.
type queuedEvent struct {
	ctx   context.Context
	event fdriver.FinalityEvent
}

// Post queues event for its listeners, who are notified under ctx.
func (c *FinalityManager) Post(ctx context.Context, event fdriver.FinalityEvent) {
	c.eventQueue <- queuedEvent{ctx: ctx, event: event}
}

func (c *FinalityManager) Run(ctx context.Context) {
	for i := 0; i < c.eventQueueWorkers; i++ {
		go c.runEventQueue(ctx)
	}
	go c.runStatusListener(ctx)
}

func (c *FinalityManager) runEventQueue(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case q := <-c.eventQueue:
			c.listenerManager.InvokeListeners(q.ctx, q.event) //nolint:contextcheck // q.ctx is the context of the commit that produced the event, carried across the queue
		}
	}
}

func (c *FinalityManager) runStatusListener(ctx context.Context) {
	ticker := time.NewTicker(checkVaultFrequency)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			txIDs := c.listenerManager.TxIDs()
			if len(txIDs) == 0 {
				c.logger.Debugf("no transactions to check vault status")
				break
			}

			newCtx, span := c.tracer.Start(ctx, "committer_status_listener")
			c.logger.DebugfContext(ctx, "check vault status for [%d] transactions", len(txIDs))
			statuses, err := c.vault.Statuses(newCtx, txIDs...)
			if err != nil {
				c.logger.Errorf("error fetching statuses: %s", err.Error())
				span.RecordError(err)
				span.End()
				continue
			}
			c.logger.DebugfContext(ctx, "got vault status for [%d] transactions, post event...", len(txIDs))
			span.AddEvent("post_events")
			for _, status := range statuses {
				// check txID status, if it is valid or invalid, post an event
				if c.postStatuses.Contains(status.ValidationCode) {
					// post the event
					c.Post(newCtx, fdriver.FinalityEvent{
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
