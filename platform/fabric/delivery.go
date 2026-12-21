/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// DeliveryCallback is called by [Delivery.Scan] and [Delivery.ScanFromBlock] for
// each transaction. Returning true or an error stops the scan.
type DeliveryCallback func(tx *ProcessedTransaction) (bool, error)

// Delivery models the Fabric's delivery service
type Delivery struct {
	delivery driver.Delivery
}

// ScanBlock invokes callback on each block of the channel, starting from the genesis block.
// It does not stop at the current height: it blocks, waiting for new blocks, until callback
// returns true or an error, or ctx ends. After a reconnect the last block received is
// delivered again, so callback must tolerate seeing a block twice.
func (d *Delivery) ScanBlock(ctx context.Context, callback driver.BlockCallback) error {
	return d.delivery.ScanBlock(ctx, callback)
}

// ScanBlockFrom is ScanBlock starting from the block with the passed number.
func (d *Delivery) ScanBlockFrom(ctx context.Context, block uint64, callback driver.BlockCallback) error {
	return d.delivery.ScanBlockFrom(ctx, block, callback)
}

// Scan invokes callback on each transaction of the channel, in block order, starting from
// the block containing the passed transaction id, or from the genesis block if txID is
// empty, a configuration transaction, or not found on the ledger. It blocks and redelivers
// as ScanBlock does, until callback returns true or an error, or ctx ends.
// It skips transactions whose header type the channel does not accept, an invalid envelope
// shadowed by a valid one with the same txID in its block, and an invalid transaction that
// does not parse; a valid transaction that does not parse ends the scan with an error.
func (d *Delivery) Scan(ctx context.Context, txID string, callback DeliveryCallback) error {
	return d.delivery.Scan(ctx, txID, func(tx driver.ProcessedTransaction) (bool, error) {
		return callback(&ProcessedTransaction{
			pt: tx,
		})
	})
}

// ScanFromBlock is Scan starting from the block with the passed number.
func (d *Delivery) ScanFromBlock(ctx context.Context, block uint64, callback DeliveryCallback) error {
	return d.delivery.ScanFromBlock(ctx, block, func(tx driver.ProcessedTransaction) (bool, error) {
		return callback(&ProcessedTransaction{
			pt: tx,
		})
	})
}
