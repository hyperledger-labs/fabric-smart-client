/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package finality holds the interfaces of the Chaguar platform's finality listener
// managers, which notify a listener when the committer reports a transaction final, and
// the lookup of the registered manager provider.
package finality

import (
	"context"
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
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

// GetListenerManager returns the ListenerManager of network and channel from the
// [ListenerManagerProvider] registered in sp.
//
// This is the bare notification-stream manager: it can only report on a transaction the
// committer has not reported on yet, and answers Unknown for one it has. Applications
// register through the channel's committer instead, ch.Committer().AddFinalityListener,
// which wraps the same manager so that an already-final transaction is resolved from the
// query service. Use this function only when you want the unwrapped manager.
func GetListenerManager(sp driver.Provider, network, channel string) (ListenerManager, error) {
	lmp, err := sp.GetService(reflect.TypeFor[*ListenerManagerProvider]())
	if err != nil {
		return nil, errors.Wrap(err, "could not find provider")
	}
	provider, ok := lmp.(ListenerManagerProvider)
	if !ok {
		return nil, errors.Errorf("unexpected provider type [%T]", lmp)
	}
	return provider.NewManager(network, channel)
}
