/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package finality holds the interfaces of the Chaguar platform's finality listener
// managers, which notify a listener when the committer reports a transaction final.
package finality

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// ListenerManager registers and removes the listeners that are notified when a
// transaction is final.
type ListenerManager interface {
	AddFinalityListener(ctx context.Context, txID dbdriver.TxID, listener fabric.FinalityListener) error
	RemoveFinalityListener(ctx context.Context, txID dbdriver.TxID, listener fabric.FinalityListener) error
}

// ListenerManagerProvider returns the ListenerManager of a network and channel. The
// Chaguar SDK registers one; an application SDK depends on this interface to get it.
type ListenerManagerProvider interface {
	NewManager(network, channel string) (ListenerManager, error)
}
