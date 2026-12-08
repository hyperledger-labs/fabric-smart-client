/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package simple

import (
	"context"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type eventHandler struct {
	receiver driver.Listener
}

type EventBus struct {
	handlers map[string][]*eventHandler
	lock     sync.RWMutex
}

func NewEventBus() *EventBus {
	return &EventBus{
		handlers: make(map[string][]*eventHandler),
		lock:     sync.RWMutex{},
	}
}

func (e *EventBus) Publish(ctx context.Context, event driver.Event) {
	if event == nil {
		return
	}

	e.lock.RLock()
	subs, ok := e.handlers[event.Topic()]
	if !ok {
		e.lock.RUnlock()
		// no subscriber ok
		return
	}
	cloned := make([]*eventHandler, len(subs))
	copy(cloned, subs)
	e.lock.RUnlock()

	// call all receivers
	for _, sub := range cloned {
		sub.receiver.OnReceive(ctx, event)
	}
}

func (e *EventBus) Subscribe(topic string, receiver driver.Listener) {
	if receiver == nil {
		return
	}

	e.lock.Lock()
	defer e.lock.Unlock()

	handlers := e.handlers[topic]
	e.handlers[topic] = append(handlers, &eventHandler{receiver: receiver})
}

func (e *EventBus) Unsubscribe(topic string, receiver driver.Listener) {
	if receiver == nil {
		return
	}

	e.lock.Lock()
	defer e.lock.Unlock()

	handlers, ok := e.handlers[topic]
	if !ok {
		// no subscriber for this topic
		return
	}

	// find receiver
	idx := findIndex(handlers, receiver)
	if idx == -1 {
		// receiver not in list
		return
	}

	// remove receiver at position idx
	last := len(handlers) - 1
	handlers[idx] = handlers[last]
	handlers[last] = nil
	handlers = handlers[0:last]

	if len(handlers) > 0 {
		e.handlers[topic] = handlers
	} else {
		// let's remove topic entry
		delete(e.handlers, topic)
	}
}

// findIndex returns the position of receiver in handlers.
// Returns -1 if not found
func findIndex(handlers []*eventHandler, receiver driver.Listener) int {
	for i, h := range handlers {
		if h.receiver == receiver {
			return i
		}
	}

	return -1
}
