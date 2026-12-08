/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

type ListenerManagerProvider interface {
	NewManager() ListenerManager
}

type ListenerManager interface {
	AddListener(txID TxID, toAdd FinalityListener) error
	RemoveListener(txID TxID, toRemove FinalityListener)
	// InvokeListeners notifies the listeners of event.TxID under ctx, the context of the
	// commit that produced event.
	InvokeListeners(ctx context.Context, event FinalityEvent)
	TxIDs() []TxID
}

// FinalityEvent contains information about the finality of a given transaction
type FinalityEvent struct {
	TxID              TxID
	ValidationCode    ValidationCode
	ValidationMessage string
	Block             BlockNum
	IndexInBlock      TxNum
	Err               error
}
