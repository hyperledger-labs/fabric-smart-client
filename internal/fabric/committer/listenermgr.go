/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"maps"
	"runtime/debug"
	"slices"
	"sync"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// FinalityListenerManager dispatches finality events to the listeners of each transaction.
type FinalityListenerManager struct {
	mutex         sync.RWMutex
	logger        Logger
	tracer        trace.Tracer
	txIDListeners map[driver.TxID][]driver.FinalityListener
}

// NewFinalityListenerTracer returns the tracer of the finality listener managers. It is
// created in this package so that its metrics are named after the committer.
func NewFinalityListenerTracer(tp tracing.Provider) trace.Tracer {
	return tp.Tracer("finality_listener_manager", tracing.WithMetricsOpts(tracing.MetricsOpts{}))
}

// NewFinalityListenerManager returns an empty listener manager that traces its
// dispatches with tracer.
func NewFinalityListenerManager(tracer trace.Tracer) *FinalityListenerManager {
	return &FinalityListenerManager{
		logger:        logging.MustGetLogger(),
		tracer:        tracer,
		txIDListeners: make(map[driver.TxID][]driver.FinalityListener),
	}
}

func (m *FinalityListenerManager) AddListener(txID driver.TxID, toAdd driver.FinalityListener) error {
	if len(txID) == 0 {
		return errors.New("tx id must be not empty")
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()

	ls, ok := m.txIDListeners[txID]
	if !ok {
		ls = []driver.FinalityListener{}
	}
	m.txIDListeners[txID] = append(ls, toAdd)

	return nil
}

func (m *FinalityListenerManager) RemoveListener(txID driver.TxID, toRemove driver.FinalityListener) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if i := slices.Index(m.txIDListeners[txID], toRemove); i >= 0 {
		ls := slices.Delete(m.txIDListeners[txID], i, i+1)
		m.txIDListeners[txID] = ls
		if len(ls) == 0 {
			delete(m.txIDListeners, txID)
		}
	}
}

func (m *FinalityListenerManager) InvokeListeners(ctx context.Context, event FinalityEvent) {
	newCtx, span := m.tracer.Start(ctx, "dispatch")
	defer span.End()
	listeners := m.cloneListeners(event.TxID)
	// c.logger.Debugf("dispatch event [%s][%d][%d]", event.TxID, event.Code, len(listeners))
	span.AddEvent("dispatch_to_listeners")
	for _, listener := range listeners {
		span.AddEvent("invoke_listener")
		m.invokeListener(newCtx, listener, event.TxID, event.ValidationCode, event.ValidationMessage)
	}
}

func (m *FinalityListenerManager) invokeListener(ctx context.Context, l driver.FinalityListener, txID driver.TxID, status driver.ValidationCode, statusMessage string) {
	defer func() {
		if r := recover(); r != nil {
			m.logger.Errorf("caught panic while running dispatching event [%s:%d:%s]: [%s][%s]", txID, status, statusMessage, r, debug.Stack())
		}
	}()
	l.OnStatus(ctx, txID, status, statusMessage)
}

func (m *FinalityListenerManager) cloneListeners(txID driver.TxID) []driver.FinalityListener {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	txListeners := m.txIDListeners[txID]
	clone := make([]driver.FinalityListener, len(txListeners))
	copy(clone, txListeners)
	delete(m.txIDListeners, txID)

	return clone
}

func (m *FinalityListenerManager) TxIDs() []driver.TxID {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	return slices.Collect(maps.Keys(m.txIDListeners))
}
