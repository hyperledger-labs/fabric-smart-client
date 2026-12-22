/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package lazy provides values that are produced only when first requested.
package lazy

import (
	"sync"
)

// Holder computes its value on first use, from the provider it was given, and
// keeps it until Reset. Use it when the owner can produce the value itself.
// Only this package implements it, so callers consume it and it may gain
// methods.
type Holder[V any] interface {
	// Get returns the value, calling the provider if no value is held. It is
	// safe for concurrent use; a provider error is returned and nothing is
	// kept, so the next Get calls the provider again.
	Get() (V, error)
	// Reset releases a held value through the closer and drops it, so the
	// next Get produces a new one. It returns the closer's error.
	Reset() error
	sealed()
}

// NewHolder returns a [Holder] that produces its value from provider on
// first use and, on Reset, releases it through closer. closer must not be nil if
// Reset may be called while a value is held.
func NewHolder[V any](provider func() (V, error), closer func(V) error) Holder[V] {
	return &lazyHolder[V]{provider: provider, closer: closer}
}

type lazyHolder[V any] struct {
	v        V
	provider func() (V, error)
	closer   func(V) error
	mu       sync.RWMutex
	set      bool
}

func (*lazyHolder[V]) sealed() {}

func (h *lazyHolder[V]) Get() (V, error) {
	h.mu.RLock()
	if h.set {
		defer h.mu.RUnlock()
		return h.v, nil
	}
	h.mu.RUnlock()

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.set {
		return h.v, nil
	}

	v, err := h.provider()
	if err != nil {
		var zero V
		return zero, err
	}

	h.v = v
	h.set = true

	return v, nil
}

func (h *lazyHolder[V]) Reset() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	var err error
	if h.set {
		err = h.closer(h.v)
	}
	var zero V
	h.v = zero
	h.set = false
	return err
}
