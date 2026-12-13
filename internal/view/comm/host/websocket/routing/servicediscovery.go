/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package routing

import (
	"context"
	"math/rand"
	"sync/atomic"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
)

// SelectionStrategy picks one address of a non-empty slice. The strategies in
// this package panic on an empty slice; callers must check the length first.
type SelectionStrategy func([]driver.PeerIPAddress) driver.PeerIPAddress

// AlwaysFirst returns a strategy that always picks the first element.
func AlwaysFirst() SelectionStrategy {
	return func(sets []driver.PeerIPAddress) driver.PeerIPAddress {
		return sets[0]
	}
}

// RoundRobin returns a strategy that cycles through the elements. It is safe
// for concurrent use; each call to RoundRobin returns a strategy with its own
// counter.
func RoundRobin() SelectionStrategy {
	it := uint64(0)
	return func(sets []driver.PeerIPAddress) driver.PeerIPAddress {
		return sets[atomic.AddUint64(&it, 1)%uint64(len(sets))]
	}
}

// Random returns a strategy that picks an element at random.
func Random() SelectionStrategy {
	return func(sets []driver.PeerIPAddress) driver.PeerIPAddress {
		return sets[rand.Int()%len(sets)]
	}
}

type serviceDiscovery struct {
	router   IDRouter
	strategy SelectionStrategy
}

func (d *serviceDiscovery) Lookup(ctx context.Context, id driver.PeerID) driver.PeerIPAddress {
	if endpoints, ok := d.router.Lookup(ctx, id); ok && len(endpoints) > 0 {
		return d.strategy(endpoints)
	}
	return ""
}

// NewServiceDiscovery returns a ServiceDiscovery that looks up addresses with
// router and picks one with strategy. Lookup returns the empty address when
// the router finds no address, so strategy never sees an empty slice.
func NewServiceDiscovery(router IDRouter, strategy SelectionStrategy) *serviceDiscovery {
	return &serviceDiscovery{
		router:   router,
		strategy: strategy,
	}
}
