/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
)

// DeliveryCallback is a callback function used to process a transaction.
// Return true, if the scan should finish.
type DeliveryCallback func(tx ProcessedTransaction) (bool, error)

// BlockCallback is called with each block delivery receives. It returns true to stop
// delivery, and an error to signal that processing the block failed.
//
// An error stops delivery for that channel and is not retried, so a callback retries
// what it can before it returns one. To end delivery without reporting a failure,
// return true instead.
type BlockCallback func(context.Context, *cb.Block) (bool, error)

// Delivery gives access to Fabric channel delivery
//
// Implemented by FSC only; methods may be added in minor releases.
type Delivery interface {
	// Start starts the channel's background block delivery. A driver without one,
	// such as Chaguar, does nothing and returns nil.
	Start(ctx context.Context) error

	// ScanBlock invokes callback on each block of the channel, starting from the genesis
	// block. It does not stop at the current height: it blocks, waiting for new blocks,
	// until callback returns true or an error, or ctx ends. After a reconnect the last
	// block received is delivered again, so callback must tolerate seeing a block twice.
	ScanBlock(ctx context.Context, callback BlockCallback) error

	// ScanBlockFrom is ScanBlock starting from the block with the passed number.
	ScanBlockFrom(ctx context.Context, block BlockNum, callback BlockCallback) error

	// Scan invokes callback on each transaction of the channel, in block order, starting from
	// the block containing the passed transaction id, or from the genesis block if txID is
	// empty, a configuration transaction, or not found on the ledger. It blocks and
	// redelivers as ScanBlock does, until callback returns true or an error, or ctx
	// ends. It skips transactions whose header type the channel does not accept, an invalid
	// envelope shadowed by a valid one with the same txID in its block, and an invalid
	// transaction that does not parse; a valid transaction that does not parse ends the scan
	// with an error.
	Scan(ctx context.Context, txID TxID, callback DeliveryCallback) error

	// ScanFromBlock is Scan starting from the block with the passed number.
	ScanFromBlock(ctx context.Context, block BlockNum, callback DeliveryCallback) error
}
