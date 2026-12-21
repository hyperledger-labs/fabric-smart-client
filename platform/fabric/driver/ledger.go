/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "context"

// LedgerInfo describes a ledger: its height and the hashes of its current and
// previous block.
type LedgerInfo struct {
	// Height is the number of blocks in the ledger.
	Height uint64
	// CurrentBlockHash is the hash of the last block.
	CurrentBlockHash []byte
	// PreviousBlockHash is the hash of the block before the last one.
	PreviousBlockHash []byte
}

// Block models a block of the ledger
//
// Implemented by FSC only; methods may be added in minor releases.
type Block interface {
	// DataAt returns the data stored at the passed index, or nil if the block holds no
	// data at that index
	DataAt(i int) []byte
	// ProcessedTransaction returns the ProcessedTransaction at passed index
	ProcessedTransaction(i int) (ProcessedTransaction, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/processed_transaction.go -fake-name ProcessedTransaction . ProcessedTransaction

// ProcessedTransaction models a transaction that has been processed by Fabric
//
// Implemented by FSC only; methods may be added in minor releases.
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

// Ledger gives access to the ledger of the channel's network. Each method queries the
// network under ctx and fails once ctx ends.
//
// Implemented by FSC only; methods may be added in minor releases.
type Ledger interface {
	// GetLedgerInfo returns the ledger info
	GetLedgerInfo(ctx context.Context) (*LedgerInfo, error)

	// GetTransactionByID retrieves a transaction by id. An unknown txID may return an error
	// wrapping ErrTxNotFound.
	GetTransactionByID(ctx context.Context, txID string) (ProcessedTransaction, error)

	// GetBlockNumberByTxID returns the number of the block where the passed transaction appears
	GetBlockNumberByTxID(ctx context.Context, txID string) (uint64, error)

	// GetBlockByNumber fetches a block by number
	GetBlockByNumber(ctx context.Context, number uint64) (Block, error)
}
