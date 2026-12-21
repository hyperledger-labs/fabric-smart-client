/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"errors"
	"testing"

	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset/kvrwset"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type mockBlock struct {
	data [][]byte
}

func (m *mockBlock) DataAt(i int) []byte {
	return m.data[i]
}

func (*mockBlock) ProcessedTransaction(_ int) (driver.ProcessedTransaction, error) {
	return nil, nil
}

type mockLedgerProcessedTx struct {
	driver.ProcessedTransaction
	txID           string
	results        []byte
	validationCode int32
}

func (m *mockLedgerProcessedTx) TxID() string {
	return m.txID
}

func (m *mockLedgerProcessedTx) Results() []byte {
	return m.results
}

func (m *mockLedgerProcessedTx) ValidationCode() int32 {
	return m.validationCode
}

type mockLedger struct {
	mockBlockNum   uint64
	mockBlockErr   error
	mockBlock      *mockBlock
	mockTxErr      error
	mockTx         *mockLedgerProcessedTx
	mockLedgerInfo *driver.LedgerInfo
	mockLedgerErr  error
}

func (m *mockLedger) GetBlockNumberByTxID(context.Context, string) (uint64, error) {
	if m.mockBlockErr != nil {
		return 0, m.mockBlockErr
	}
	return m.mockBlockNum, nil
}

func (m *mockLedger) GetTransactionByID(context.Context, string) (driver.ProcessedTransaction, error) {
	if m.mockTxErr != nil {
		return nil, m.mockTxErr
	}
	return m.mockTx, nil
}

func (m *mockLedger) GetBlockByNumber(context.Context, uint64) (driver.Block, error) {
	if m.mockBlockErr != nil {
		return nil, m.mockBlockErr
	}
	return m.mockBlock, nil
}

func (m *mockLedger) GetLedgerInfo(context.Context) (*driver.LedgerInfo, error) {
	if m.mockLedgerErr != nil {
		return nil, m.mockLedgerErr
	}
	return m.mockLedgerInfo, nil
}

func TestLedger(t *testing.T) {
	t.Parallel()

	ml := &mockLedger{
		mockBlockNum: 10,
		mockBlock:    &mockBlock{data: [][]byte{[]byte("data0"), []byte("data1")}},
		mockTx: &mockLedgerProcessedTx{
			txID:           "tx1",
			results:        []byte("results1"),
			validationCode: 0,
		},
		mockLedgerInfo: &driver.LedgerInfo{
			Height:           5,
			CurrentBlockHash: []byte("hash"),
		},
	}
	ledger := &Ledger{l: ml}

	// Test GetBlockNumberByTxID
	num, err := ledger.GetBlockNumberByTxID(t.Context(), "tx1")
	require.NoError(t, err)
	require.Equal(t, uint64(10), num)

	// Test GetLedgerInfo
	info, err := ledger.GetLedgerInfo(t.Context())
	require.NoError(t, err)
	require.NotNil(t, info)
	require.Equal(t, uint64(5), info.Height)
	require.Equal(t, []byte("hash"), info.CurrentBlockHash)

	// Test GetLedgerInfo error
	ml.mockLedgerErr = errors.New("ledger error")
	_, err = ledger.GetLedgerInfo(t.Context())
	require.ErrorContains(t, err, "ledger error")

	// Test GetTransactionByID
	ml.mockLedgerErr = nil
	pt, err := ledger.GetTransactionByID(t.Context(), "tx1")
	require.NoError(t, err)
	require.Equal(t, "tx1", pt.TxID())
	require.Equal(t, []byte("results1"), pt.Results())
	require.Equal(t, int32(0), pt.ValidationCode())

	// Test GetTransactionByID error
	ml.mockTxErr = errors.New("tx not found")
	_, err = ledger.GetTransactionByID(t.Context(), "tx2")
	require.ErrorContains(t, err, "tx not found")

	// Test GetBlockByNumber
	ml.mockBlockErr = nil
	b, err := ledger.GetBlockByNumber(t.Context(), 1)
	require.NoError(t, err)
	require.Equal(t, []byte("data0"), b.DataAt(0))

	// Test GetBlockByNumber error
	ml.mockBlockErr = errors.New("block not found")
	_, err = ledger.GetBlockByNumber(t.Context(), 2)
	require.ErrorContains(t, err, "block not found")

	// Test non-zero validation code
	ml.mockTxErr = nil
	ml.mockTx = &mockLedgerProcessedTx{
		txID:           "tx3",
		results:        []byte("results3"),
		validationCode: 1, // non-zero validation code
	}
	pt, err = ledger.GetTransactionByID(t.Context(), "tx3")
	require.NoError(t, err)
	require.Equal(t, int32(1), pt.ValidationCode())
}

func TestProcessedTransactionReadWriteSet(t *testing.T) {
	t.Parallel()

	kv, err := proto.Marshal(&kvrwset.KVRWSet{
		Reads:  []*kvrwset.KVRead{{Key: "r", Version: &kvrwset.Version{BlockNum: 3, TxNum: 1}}},
		Writes: []*kvrwset.KVWrite{{Key: "k", Value: []byte("v")}},
	})
	require.NoError(t, err)
	results, err := proto.Marshal(&rwset.TxReadWriteSet{
		DataModel: rwset.TxReadWriteSet_KV,
		NsRwset:   []*rwset.NsReadWriteSet{{Namespace: "ns", Rwset: kv}},
	})
	require.NoError(t, err)

	pt := &ProcessedTransaction{pt: &mockLedgerProcessedTx{results: results}}
	rws, err := pt.ReadWriteSet()
	require.NoError(t, err)
	value, err := rws.GetWrite("ns", "k")
	require.NoError(t, err)
	require.Equal(t, []byte("v"), value)
	_, err = rws.GetReadVersion("ns", "r")
	require.NoError(t, err)

	pt = &ProcessedTransaction{pt: &mockLedgerProcessedTx{results: []byte("not a read-write set")}}
	_, err = pt.ReadWriteSet()
	require.Error(t, err)
}
