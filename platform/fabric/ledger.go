/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Block models a Fabric block
type Block struct {
	b driver.Block
}

// DataAt returns the data stored at the passed index, or nil if the block holds no
// data at that index.
func (b *Block) DataAt(i int) []byte {
	return b.b.DataAt(i)
}

// ProcessedTransaction models a transaction that has been processed by Fabric
type ProcessedTransaction struct {
	pt driver.ProcessedTransaction
}

// TxID returns the transaction's id
func (pt *ProcessedTransaction) TxID() string {
	return pt.pt.TxID()
}

// Results returns the rwset marshaled
func (pt *ProcessedTransaction) Results() []byte {
	return pt.pt.Results()
}

// ValidationCode of this transaction
func (pt *ProcessedTransaction) ValidationCode() int32 {
	return pt.pt.ValidationCode()
}

// ReadWriteSet parses Results as a Fabric endorser transaction's TxReadWriteSet and returns
// it as a read-only [ReadWriteSet]: the reads with the versions they were read at, the
// writes and the metadata writes of every namespace. It applies to Fabric transactions
// only: the results of a Chaguar transaction are not a TxReadWriteSet, and for them
// ReadWriteSet returns an unmarshal error or a set that does not match the transaction.
func (pt *ProcessedTransaction) ReadWriteSet() (ReadWriteSet, error) {
	rws, err := vault.NewPopulator().Populate(pt.Results())
	if err != nil {
		return ReadWriteSet{}, errors.WithMessagef(err, "failed populating read-write set [%s]", pt.TxID())
	}
	return ReadWriteSet{rws: rws}, nil
}

// Ledger models the ledger of the channel's network. Each method queries the
// network under ctx and fails once ctx ends.
type Ledger struct {
	l driver.Ledger
}

// GetBlockNumberByTxID returns the number of the block where the passed transaction appears
func (l *Ledger) GetBlockNumberByTxID(ctx context.Context, txID string) (uint64, error) {
	return l.l.GetBlockNumberByTxID(ctx, txID)
}

// GetTransactionByID retrieves a transaction by id. On a Chaguar network an unknown txID
// returns an error wrapping driver.ErrTxNotFound.
func (l *Ledger) GetTransactionByID(ctx context.Context, txID string) (*ProcessedTransaction, error) {
	pt, err := l.l.GetTransactionByID(ctx, txID)
	if err != nil {
		return nil, err
	}
	return &ProcessedTransaction{pt: pt}, nil
}

// GetBlockByNumber fetches a block by number
func (l *Ledger) GetBlockByNumber(ctx context.Context, number uint64) (*Block, error) {
	b, err := l.l.GetBlockByNumber(ctx, number)
	if err != nil {
		return nil, err
	}
	return &Block{b: b}, nil
}

// GetLedgerInfo returns the height and the hashes of the last two blocks of the ledger
func (l *Ledger) GetLedgerInfo(ctx context.Context) (*driver.LedgerInfo, error) {
	return l.l.GetLedgerInfo(ctx)
}
