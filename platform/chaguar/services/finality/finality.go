/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package finality holds the interfaces of the Chaguar platform's finality listener
// managers, which notify a listener when the committer reports a transaction final.
package finality

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Manager registers and removes the listeners that are notified when a
// transaction is final.
//
// Implemented by FSC only; methods may be added in minor releases.
type Manager interface {
	// AddFinalityListener registers listener for txID. If it returns nil and listener
	// is not removed first, listener is called once: with the status of txID once txID
	// is final, or with [driver.Unknown] if no verdict arrives in time or the Manager
	// stops. It is called on another goroutine, possibly before AddFinalityListener
	// returns, on a context that ctx's cancellation does not reach and that has a
	// deadline, unless the Manager settles listener as it is added because the
	// transaction is already final.
	AddFinalityListener(ctx context.Context, txID string, listener driver.FinalityListener) error
	// RemoveFinalityListener unregisters listener for txID.
	RemoveFinalityListener(ctx context.Context, txID string, listener driver.FinalityListener) error
}

// ManagerProvider returns the Manager of a network. All channels of a network
// share its Manager, which holds one notification stream to the committer. The
// Chaguar SDK registers one; an application SDK depends on this interface to get it.
//
// The Manager it returns does not ask the query service when a listener is added, so
// a listener added for a transaction that is already final can get [driver.Unknown]
// once notificationService.requestTimeout or notificationService.listenerTTL passes.
// A caller that needs the status either way registers through the channel's
// committer, or asks the network's query service
// (platform/chaguar/services/queryservice) first.
//
// Implemented by FSC only; methods may be added in minor releases.
type ManagerProvider interface {
	// Manager returns the Manager of network, built on the first call and
	// shared afterwards.
	Manager(network string) (Manager, error)
}
