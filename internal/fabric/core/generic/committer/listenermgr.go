/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"runtime/debug"
	"sync"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/maps"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/slices"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

type finalityListenerManagerProvider struct {
	logger Logger
	tracer trace.Tracer
}

func NewFinalityListenerManagerProvider(tracerProvider tracing.Provider) *finalityListenerManagerProvider {
	return &finalityListenerManagerProvider{
		logger: logging.MustGetLogger(),
		tracer: tracerProvider.Tracer("finality_listener_manager", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
	}
}

func (p *finalityListenerManagerProvider) NewManager() fdriver.ListenerManager {
	return newFinalityListenerManager(p.logger, p.tracer)
}

type finalityListenerManager struct {
	mutex         sync.RWMutex
	logger        Logger
	tracer        trace.Tracer
	txIDListeners map[fdriver.TxID][]fdriver.FinalityListener
}

func newFinalityListenerManager(logger Logger, tracer trace.Tracer) *finalityListenerManager {
	return &finalityListenerManager{
		logger:        logger,
		tracer:        tracer,
		txIDListeners: make(map[fdriver.TxID][]fdriver.FinalityListener),
	}
}

func (c *finalityListenerManager) AddListener(txID fdriver.TxID, toAdd fdriver.FinalityListener) error {
	if len(txID) == 0 {
		return errors.New("tx id must be not empty")
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()

	ls, ok := c.txIDListeners[txID]
	if !ok {
		ls = []fdriver.FinalityListener{}
	}
	c.txIDListeners[txID] = append(ls, toAdd)

	return nil
}

func (c *finalityListenerManager) RemoveListener(txID fdriver.TxID, toRemove fdriver.FinalityListener) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if ls, ok := slices.Remove(c.txIDListeners[txID], toRemove); ok {
		c.txIDListeners[txID] = ls
		if len(ls) == 0 {
			delete(c.txIDListeners, txID)
		}
	}
}

func (c *finalityListenerManager) InvokeListeners(ctx context.Context, event fdriver.FinalityEvent) {
	newCtx, span := c.tracer.Start(ctx, "dispatch")
	defer span.End()
	listeners := c.cloneListeners(event.TxID)
	// c.logger.Debugf("dispatch event [%s][%d][%d]", event.TxID, event.Code, len(listeners))
	span.AddEvent("dispatch_to_listeners")
	for _, listener := range listeners {
		span.AddEvent("invoke_listener")
		c.invokeListener(newCtx, listener, event.TxID, event.ValidationCode, event.ValidationMessage)
	}
}

func (c *finalityListenerManager) invokeListener(ctx context.Context, l fdriver.FinalityListener, txID fdriver.TxID, status fdriver.ValidationCode, statusMessage string) {
	defer func() {
		if r := recover(); r != nil {
			c.logger.Errorf("caught panic while running dispatching event [%s:%d:%s]: [%s][%s]", txID, status, statusMessage, r, debug.Stack())
		}
	}()
	l.OnStatus(ctx, txID, status, statusMessage)
}

func (c *finalityListenerManager) cloneListeners(txID fdriver.TxID) []fdriver.FinalityListener {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	txListeners := c.txIDListeners[txID]
	clone := make([]fdriver.FinalityListener, len(txListeners))
	copy(clone, txListeners)
	delete(c.txIDListeners, txID)

	return clone
}

func (c *finalityListenerManager) TxIDs() []fdriver.TxID {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return maps.Keys(c.txIDListeners)
}
