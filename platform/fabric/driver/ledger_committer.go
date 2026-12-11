/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

// FinalityListener is the interface that must be implemented to receive transaction status notifications
type FinalityListener interface {
	// OnStatus is called when the status of a transaction changes, or it is already valid or invalid.
	//
	// WARNING: OnStatus MUST observe ctx.Done() and return promptly. Nothing can force a
	// return, so honoring cancellation is the implementation's responsibility: hand slow
	// or blocking work to your own queue and return, rather than blocking here.
	//
	// Every driver runs OnStatus on a bounded worker pool, so a callback that blocks
	// does not merely cost its own goroutine: it holds a worker, and enough stuck
	// callbacks stop finality delivery altogether. On a Chaguar network, ctx carries a
	// deadline when the notification stream reports the status; a listener added for a
	// transaction that is already final runs on its own goroutine, on a ctx without one.
	OnStatus(ctx context.Context, txID TxID, status ValidationCode, statusMessage string)
}
