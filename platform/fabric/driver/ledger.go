/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "context"

type LedgerInfo struct {
	Height            uint64
	CurrentBlockHash  []byte
	PreviousBlockHash []byte
}

// Block models a block of the ledger
type Block interface {
	// DataAt returns the data stored at the passed index, or nil if the block holds no
	// data at that index
	DataAt(i int) []byte
	// ProcessedTransaction returns the ProcessedTransaction at passed index
	ProcessedTransaction(i int) (ProcessedTransaction, error)
}

// ProcessedTransaction models a transaction that has been processed by Fabric
type ProcessedTransaction interface {
	// TxID returns the transaction's id
	TxID() string
	// Results returns the rwset marshaled
	Results() []byte
	// ValidationCode of this transaction
	ValidationCode() int32
	// IsValid returns true if the transaction is valid, false otherwise
	IsValid() bool
	// Envelope returns the Fabric envelope
	Envelope() []byte
}

// Ledger gives access to the remote ledger. Each method queries the network under
// ctx and fails once ctx ends.
type Ledger interface {
	// GetLedgerInfo returns the ledger info
	GetLedgerInfo(ctx context.Context) (*LedgerInfo, error)

	// GetTransactionByID retrieves a transaction by id
	GetTransactionByID(ctx context.Context, txID string) (ProcessedTransaction, error)

	// GetBlockNumberByTxID returns the number of the block where the passed transaction appears
	GetBlockNumberByTxID(ctx context.Context, txID string) (uint64, error)

	// GetBlockByNumber fetches a block by number
	GetBlockByNumber(ctx context.Context, number uint64) (Block, error)
}
