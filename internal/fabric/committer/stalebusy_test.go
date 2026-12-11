/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer/fake"
	fvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault/vaulttest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// A node that endorsed a transaction and restarted before it was ordered keeps
// it Busy. When Fabric orders it as valid after the node discarded it, Fabric's
// verdict wins: the writes rebuilt from the block envelope are applied and the
// vault agrees with the finality event.
func TestDiscardedBusyTxCommittedWhenOrderedLater(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()

	store, err := vaulttest.OpenSqliteVault(t.Context(), "node", dir)
	require.NoError(t, err)
	v := vault.NewVault(fvault.NewCachedVault(store, 0), &disabled.Provider{}, noop.NewTracerProvider())
	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)
	rws.Done()
	require.NoError(t, store.Close())

	// Restart: the read-write set held in memory is gone, the Busy status is not.
	store, err = vaulttest.OpenSqliteVault(t.Context(), "node", dir)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	c := &Committer{
		logger:          logger,
		ChannelConfig:   &fake.ChannelConfig{IDValue: "ch"},
		Vault:           vault.NewVault(fvault.NewCachedVault(store, 0), &disabled.Provider{}, noop.NewTracerProvider()),
		EnvelopeService: &fake.EnvelopeService{},
		TransactionManager: &fake.TransactionManager{
			NewProcessedFromPayloadFn: func([]byte) (driver.ProcessedTransaction, int32, error) {
				return &fake.ProcessedTransaction{}, int32(cb.HeaderType_ENDORSER_TRANSACTION), nil
			},
		},
		ProcessorManager: &fake.ProcessorManager{},
	}
	// Stands in for decoding the block envelope into the vault.
	c.RWSetLoader = &fake.RWSetLoader{
		GetFromEnvelopeFn: func(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
			rws, err := c.Vault.NewRWSet(ctx, txID)
			if err != nil {
				return nil, nil, err
			}
			return rws, nil, rws.SetState(ctx, "ns", "key", []byte("value"))
		},
	}
	require.False(t, c.Vault.RWSExists(ctx, "tx1"))
	vc, _, err := c.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, driver.Busy, vc)

	require.NoError(t, c.DiscardTx(ctx, "tx1", "stale"))

	metadata := make([][]byte, int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER)+1)
	metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER] = []byte{uint8(pb.TxValidationCode_VALID)}
	event, err := c.HandleEndorserTransaction(ctx, &cb.BlockMetadata{Metadata: metadata}, CommitTx{
		TxID: "tx1", BlkNum: 7, Envelope: &cb.Envelope{},
	})
	require.NoError(t, err)
	require.Equal(t, driver.Valid, event.ValidationCode)
	require.NoError(t, event.Err)

	vc, message, err := c.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, driver.Valid, vc)
	require.Empty(t, message)

	qe, err := c.Vault.NewQueryExecutor(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, qe.Done()) }()
	read, err := qe.GetState(ctx, "ns", "key")
	require.NoError(t, err)
	require.Equal(t, []byte("value"), read.Raw)
}
