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
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// A responder on this node may hold a transaction's read-write set open when
// the committer reaches the transaction's block. The block is retried, and once
// the responder closes its set the transaction gets Fabric's verdict, with the
// writes of the block envelope.
//
// In the stored cases the node keeps the transaction's envelope and status but
// no read-write set, as after a restart, so the committer loads the stored
// envelope and matches it against the block.
func TestCommitRetriesWhileResponderHoldsRWSetOpen(t *testing.T) {
	t.Parallel()

	const (
		beforeBlock  = "before the block"
		afterStatus  = "after the status read"
		beforeCommit = "between loading the envelope and committing"
		atLoad       = "while loading the stored envelope"
		atMatch      = "before matching the stored envelope"
	)
	for _, tc := range []struct {
		opens string
		code  pb.TxValidationCode
		want  driver.ValidationCode
	}{
		{opens: beforeBlock, code: pb.TxValidationCode_VALID, want: driver.Valid},
		{opens: afterStatus, code: pb.TxValidationCode_VALID, want: driver.Valid},
		{opens: beforeCommit, code: pb.TxValidationCode_VALID, want: driver.Valid},
		{opens: beforeBlock, code: pb.TxValidationCode_MVCC_READ_CONFLICT, want: driver.Invalid},
		{opens: atLoad, code: pb.TxValidationCode_VALID, want: driver.Valid},
		{opens: atMatch, code: pb.TxValidationCode_VALID, want: driver.Valid},
	} {
		t.Run(tc.opens+"/"+tc.code.String(), func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store, err := vaulttest.OpenSqliteVault(t.Context(), "node", t.TempDir())
			require.NoError(t, err)
			defer func() { _ = store.Close() }()
			v := vault.NewVault(fvault.NewCachedVault(store, 0), &disabled.Provider{}, noop.NewTracerProvider())
			stored := tc.opens == atLoad || tc.opens == atMatch
			if stored {
				rws, err := v.NewRWSet(ctx, "tx1")
				require.NoError(t, err)
				rws.Done()
				_, err = v.UnmapInterceptor("tx1")
				require.NoError(t, err)
			}

			// The responder writes a value of its own, so the test can tell
			// whose writes were committed.
			var responder driver.RWSet
			openResponder := func(at string) {
				if tc.opens != at || responder != nil {
					return
				}
				var err error
				responder, err = v.NewRWSet(ctx, "tx1")
				require.NoError(t, err)
				require.NoError(t, responder.SetState(ctx, "ns", "key", []byte("responder")))
			}

			c := &Committer{
				logger:        logger,
				metrics:       NewMetrics(noop.NewTracerProvider(), &fake.MetricsProvider{}, "net", "ch"),
				ChannelConfig: &fake.ChannelConfig{IDValue: "ch", Retries: 1},
				// The responder closes its set right after Match, before the
				// committer could discard the transaction.
				Vault: &matchHook{Vault: v, around: func(match func() error) error {
					openResponder(atMatch)
					err := match()
					if tc.opens == atMatch {
						responder.Done()
					}
					return err
				}},
				ProcessNamespaces: []string{"ns"},
				EnvelopeService: &fake.EnvelopeService{
					ExistsFn: func(context.Context, string) bool {
						openResponder(atLoad)
						return stored
					},
					StoreEnvelopeFn: func(context.Context, string, []byte) error {
						openResponder(afterStatus)
						return nil
					},
				},
				TransactionManager: &fake.TransactionManager{
					NewProcessedFromPayloadFn: func([]byte) (driver.ProcessedTransaction, int32, error) {
						return &fake.ProcessedTransaction{ResultsBytes: []byte("results")}, int32(cb.HeaderType_ENDORSER_TRANSACTION), nil
					},
				},
				ProcessorManager: &fake.ProcessorManager{
					ProcessByIDFn: func(context.Context, string, driver.TxID) error {
						openResponder(beforeCommit)
						return nil
					},
				},
				RWSetLoader: &fake.RWSetLoader{
					InspectFromEnvFn: func(context.Context, driver.TxID, []byte) (driver.RWSet, driver.ProcessTransaction, error) {
						return &fake.RWSet{NamespacesList: []vstore.Namespace{"ns"}}, nil, nil
					},
					// Stands in for decoding the block envelope into the vault.
					GetFromEnvelopeFn: func(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
						rws, err := v.NewRWSet(ctx, txID)
						if err != nil {
							return nil, nil, err
						}
						return rws, nil, rws.SetState(ctx, "ns", "key", []byte("ordered"))
					},
					GetFromETxFn: func(context.Context, driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
						return nil, nil, errors.New("transaction does not exist")
					},
				},
			}
			openResponder(beforeBlock)

			metadata := make([][]byte, int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER)+1)
			metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER] = []byte{uint8(tc.code)}
			attempts := 0
			var firstErr error
			c.commitBlock = func(ctx context.Context, _ *cb.Block) error {
				attempts++
				_, err := c.HandleEndorserTransaction(ctx, &cb.BlockMetadata{Metadata: metadata}, CommitTx{
					TxID: "tx1", BlkNum: 7, Envelope: &cb.Envelope{},
				})
				if attempts == 1 {
					firstErr = err
					// The responder closes its set while the block waits.
					responder.Done()
				}
				return err
			}

			require.NoError(t, c.Commit(ctx, &cb.Block{Header: &cb.BlockHeader{Number: 7}}))
			require.Equal(t, 2, attempts)
			require.ErrorIs(t, firstErr, vault.ErrRWSetOpen)

			vc, _, err := c.Status(ctx, "tx1")
			require.NoError(t, err)
			require.Equal(t, tc.want, vc)
			require.False(t, v.RWSExists(ctx, "tx1"))
			if tc.want == driver.Valid {
				qe, err := v.NewQueryExecutor(ctx)
				require.NoError(t, err)
				defer func() { require.NoError(t, qe.Done()) }()
				read, err := qe.GetState(ctx, "ns", "key")
				require.NoError(t, err)
				require.Equal(t, []byte("ordered"), read.Raw)
			}
		})
	}
}

// matchHook runs every Match through around.
type matchHook struct {
	*vault.Vault
	around func(match func() error) error
}

func (m *matchHook) Match(ctx context.Context, txID driver.TxID, rwsRaw []byte) error {
	return m.around(func() error { return m.Vault.Match(ctx, txID, rwsRaw) })
}
