/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault_test

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice"
)

// mockMDS implements fdriver.MetadataService for exercising the field-mapping read fallback.
type mockMDS struct {
	fieldMappings      map[string]fdriver.TransientMap // keyed by string(valueDigest)
	getFieldMappingErr error
}

func (*mockMDS) Exists(context.Context, string) bool                                { return false }
func (*mockMDS) StoreTransient(context.Context, string, fdriver.TransientMap) error { return nil }
func (*mockMDS) LoadTransient(context.Context, string) (fdriver.TransientMap, error) {
	return nil, nil
}

func (m *mockMDS) PutFieldMapping(_ context.Context, _, _ string, valueDigest []byte, mapping fdriver.TransientMap) error {
	if m.fieldMappings == nil {
		m.fieldMappings = map[string]fdriver.TransientMap{}
	}
	m.fieldMappings[string(valueDigest)] = mapping
	return nil
}

func (m *mockMDS) GetFieldMapping(_ context.Context, _, _ string, valueDigest []byte) (fdriver.TransientMap, error) {
	if m.getFieldMappingErr != nil {
		return nil, m.getFieldMappingErr
	}
	return m.fieldMappings[string(valueDigest)], nil
}

func TestVaultX_GetStateMetadataServesStoreOnMiss(t *testing.T) {
	t.Parallel()

	committed := []byte("committed-on-ledger-value")
	digest := sha256.Sum256(committed)
	origKey, err := fabric.CreateCompositeKey("S", []string{"1234"})
	require.NoError(t, err)
	fmKey, err := fabric.CreateCompositeKey("field_mapping", []string{"asset_transfer", "S", "1234"})
	require.NoError(t, err)
	stored := fdriver.TransientMap{fmKey: []byte(`{"_root_":"cHJlaW1hZ2U="}`)}

	qs := newMockQueryService()
	qs.setState("asset_transfer", origKey, committed, 1)
	mds := &mockMDS{fieldMappings: map[string]fdriver.TransientMap{string(digest[:]): stored}}

	v := vault.NewVault(qs, mds)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(t, err)

	meta, err := rws.GetStateMetadata(t.Context(), "asset_transfer", origKey, fdriver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, stored[fmKey], meta[fmKey])
}

// A read, a write that pins its namespace, and the validity check reach the query service
// under the caller's context, so a cancelled context fails them.
func TestVaultX_RWSetHonorsCancelledContext(t *testing.T) {
	t.Parallel()

	qs := newMockQueryService()
	qs.setState("ns", "k", []byte("v"), 1)
	v := vault.NewVault(qs, &mockMDS{})
	rws, err := v.NewRWSet(t.Context(), "tx1")
	require.NoError(t, err)
	_, err = rws.GetState(t.Context(), "ns", "k")
	require.NoError(t, err)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = rws.GetState(cancelled, "other", "k")
	require.ErrorIs(t, err, context.Canceled, "a read")
	require.ErrorIs(t, rws.SetState(cancelled, "fresh", "k", []byte("v")), context.Canceled, "a write that pins its namespace")
	require.ErrorIs(t, rws.IsValid(cancelled), context.Canceled, "the validity check")
}

// mockQueryService implements queryservice.QueryService for testing
type mockQueryService struct {
	states         map[fdriver.Namespace]map[fdriver.PKey]fdriver.VaultValue
	txStatuses     map[string]int32
	getStatesCount atomic.Int32
	getStatesErr   error
	getStateErr    error
	txStatusesErr  error

	// queryMu guards lastGetStates, which records the shape of the most recent batch so
	// tests can assert on how a query was assembled.
	queryMu       sync.Mutex
	lastGetStates map[fdriver.Namespace][]fdriver.PKey
}

func newMockQueryService() *mockQueryService {
	return &mockQueryService{
		states:     make(map[fdriver.Namespace]map[fdriver.PKey]fdriver.VaultValue),
		txStatuses: make(map[string]int32),
	}
}

func (m *mockQueryService) GetState(ctx context.Context, ns fdriver.Namespace, key fdriver.PKey) (*fdriver.VaultValue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.getStateErr != nil {
		return nil, m.getStateErr
	}
	if val, ok := m.states[ns][key]; ok {
		return &val, nil
	}
	return nil, nil
}

// lastQuery returns the namespace/key map of the most recent GetStates call.
func (m *mockQueryService) lastQuery() map[fdriver.Namespace][]fdriver.PKey {
	m.queryMu.Lock()
	defer m.queryMu.Unlock()
	return m.lastGetStates
}

func (m *mockQueryService) GetStates(ctx context.Context, keys map[fdriver.Namespace][]fdriver.PKey) (map[fdriver.Namespace]map[fdriver.PKey]fdriver.VaultValue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.getStatesCount.Add(1)
	m.queryMu.Lock()
	m.lastGetStates = keys
	m.queryMu.Unlock()
	if m.getStatesErr != nil {
		return nil, m.getStatesErr
	}
	result := make(map[fdriver.Namespace]map[fdriver.PKey]fdriver.VaultValue)
	for ns, keyList := range keys {
		result[ns] = make(map[fdriver.PKey]fdriver.VaultValue)
		for _, key := range keyList {
			if val, ok := m.states[ns][key]; ok {
				result[ns][key] = val
			}
		}
	}
	return result, nil
}

func (m *mockQueryService) GetTransactionStatus(_ context.Context, txID string) (int32, error) {
	if status, ok := m.txStatuses[txID]; ok {
		return status, nil
	}
	return 0, nil
}

func (m *mockQueryService) GetTransactionStatuses(ctx context.Context, txIDs []string) (map[string]int32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.txStatusesErr != nil {
		return nil, m.txStatusesErr
	}
	out := make(map[string]int32, len(txIDs))
	for _, txID := range txIDs {
		if status, ok := m.txStatuses[txID]; ok {
			out[txID] = status
		}
	}
	return out, nil
}

func (*mockQueryService) GetConfigTransaction(context.Context) (*queryservice.ConfigTransactionInfo, error) {
	return nil, nil
}

func (*mockQueryService) GetNamespacePolicies(context.Context) (*applicationpb.NamespacePolicies, error) {
	return nil, nil
}

func (m *mockQueryService) setState(ns fdriver.Namespace, key fdriver.PKey, value []byte, version uint64) {
	if _, ok := m.states[ns]; !ok {
		m.states[ns] = make(map[fdriver.PKey]fdriver.VaultValue)
	}
	m.states[ns][key] = fdriver.VaultValue{
		Raw:     value,
		Version: protowire.AppendVarint(nil, version),
	}
}

func (m *mockQueryService) setTxStatus(txID string, status int32) {
	m.txStatuses[txID] = status
}

func TestVaultX_NewQueryExecutor(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("value1"), 1)

	v := vault.NewVault(qs, nil)

	ctx := context.Background()
	qe, err := v.NewQueryExecutor(ctx)
	require.NoError(t, err)
	require.NotNil(t, qe)

	// Test GetState
	read, err := qe.GetState(ctx, "ns1", "key1")
	require.NoError(t, err)
	require.NotNil(t, read)
	require.Equal(t, "key1", read.Key)
	require.Equal(t, []byte("value1"), read.Raw)

	// Test non-existent key
	read, err = qe.GetState(ctx, "ns1", "nonexistent")
	require.NoError(t, err)
	require.Nil(t, read)

	// Cleanup
	err = qe.Done()
	require.NoError(t, err)
}

func TestVaultX_QueryExecutor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("value1"), 4)

	qe, err := vault.NewVault(qs, nil).NewQueryExecutor(ctx)
	require.NoError(t, err)

	meta, version, err := qe.GetStateMetadata(ctx, "ns1", "key1")
	require.NoError(t, err)
	require.Nil(t, meta)
	require.Equal(t, vault.MarshalVersion(4), version)

	meta, version, err = qe.GetStateMetadata(ctx, "ns1", "missing")
	require.NoError(t, err)
	require.Nil(t, meta)
	require.Nil(t, version)

	_, err = qe.GetStateRange(ctx, "ns1", "a", "z")
	require.ErrorContains(t, err, "GetStateRange not supported")

	qs.getStateErr = errors.New("simulated failure")
	_, err = qe.GetState(ctx, "ns1", "key1")
	require.ErrorContains(t, err, "failed to get state for namespace=ns1, key=key1")
	_, _, err = qe.GetStateMetadata(ctx, "ns1", "key1")
	require.ErrorContains(t, err, "failed to get state metadata for namespace=ns1, key=key1")
}

// TestVaultX_ReadsFollowTheCallersContext checks that the query executor and Statuses pass
// their context to the query service, so a cancelled view stops its reads.
func TestVaultX_ReadsFollowTheCallersContext(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("value1"), 1)
	v := vault.NewVault(qs, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	qe, err := v.NewQueryExecutor(ctx)
	require.NoError(t, err)
	_, err = qe.GetState(ctx, "ns1", "key1")
	require.ErrorIs(t, err, context.Canceled)
	_, _, err = qe.GetStateMetadata(ctx, "ns1", "key1")
	require.ErrorIs(t, err, context.Canceled)
	_, err = v.Statuses(ctx, "tx1")
	require.ErrorIs(t, err, context.Canceled)
}

func TestVaultX_NewRWSet(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("value1"), 1)

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)
	require.NotNil(t, rws)

	// Test SetState
	err = rws.SetState(ctx, "ns1", "key2", []byte("value2"))
	require.NoError(t, err)

	// Test GetState (should return from write set)
	val, err := rws.GetState(ctx, "ns1", "key2")
	require.NoError(t, err)
	require.Equal(t, []byte("value2"), val)

	// Test GetState from storage
	val, err = rws.GetState(ctx, "ns1", "key1")
	require.NoError(t, err)
	require.Equal(t, []byte("value1"), val)

	// Test NumWrites
	require.Equal(t, 1, rws.NumWrites("ns1"))

	// Test NumReads
	require.Equal(t, 1, rws.NumReads("ns1"))
}

func TestVaultX_NewRWSetFromBytes(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	// Create an RWSet and marshal it
	rws1, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	err = rws1.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)

	bytes, err := rws1.Bytes()
	require.NoError(t, err)

	// Create new RWSet from bytes
	rws2, err := v.NewRWSetFromBytes(ctx, "tx2", bytes)
	require.NoError(t, err)
	require.NotNil(t, rws2)

	// Verify the content
	require.Equal(t, 1, rws2.NumWrites("ns1"))
}

// A serialized message other than applicationpb.Tx must not load as an empty RWSet.
func TestVaultX_RejectsForeignRWSetBytes(t *testing.T) {
	t.Parallel()
	v := vault.NewVault(newMockQueryService(), nil)
	ctx := context.Background()
	raw, err := proto.Marshal(&cb.ChannelHeader{Type: int32(cb.HeaderType_MESSAGE), ChannelId: "ch", TxId: "tx1"})
	require.NoError(t, err)

	_, err = v.NewRWSetFromBytes(ctx, "tx1", raw)
	require.ErrorContains(t, err, "unknown fields")

	_, err = v.InspectRWSet(ctx, raw)
	require.ErrorContains(t, err, "unknown fields")

	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)
	require.ErrorContains(t, rws.AppendRWSet(raw), "unknown fields")
}

func TestVaultX_Status(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setTxStatus("tx1", 1) // COMMITTED

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	code, msg, err := v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, fdriver.Valid, code)
	require.Equal(t, "COMMITTED", msg)
}

// TestVaultX_Status_Unknown asserts that Status agrees with Statuses on the "committer doesn't know
// this tx" case: it reports Unknown ("not final yet") without an error, rather than surfacing the
// unknown-tx condition as a failure to a caller polling an in-flight transaction.
func TestVaultX_Status_Unknown(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	// tx1 intentionally left unset => committer does not know it yet.

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	code, msg, err := v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, fdriver.Unknown, code)
	require.Empty(t, msg)
}

func TestVaultX_Statuses(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setTxStatus("tx1", 1) // COMMITTED
	qs.setTxStatus("tx2", 0) // UNSPECIFIED
	// tx3 is intentionally left unset: the batched query omits transactions the committer does not
	// know, and Statuses must report those as Unknown ("not final yet") in the right position.

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	statuses, err := v.Statuses(ctx, "tx1", "tx3", "tx2")
	require.NoError(t, err)
	require.Len(t, statuses, 3)

	// Order matches the input, not the (unordered) map returned by the batched query.
	require.Equal(t, fdriver.TxID("tx1"), statuses[0].TxID)
	require.Equal(t, fdriver.Valid, statuses[0].ValidationCode)

	require.Equal(t, fdriver.TxID("tx3"), statuses[1].TxID)
	require.Equal(t, fdriver.Unknown, statuses[1].ValidationCode)

	require.Equal(t, fdriver.TxID("tx2"), statuses[2].TxID)
	require.Equal(t, fdriver.Unknown, statuses[2].ValidationCode)
}

func TestVaultX_StatusMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		status committerpb.Status
		want   fdriver.ValidationCode
	}{
		{committerpb.Status_COMMITTED, fdriver.Valid},
		{committerpb.Status_STATUS_UNSPECIFIED, fdriver.Unknown},
		{committerpb.Status_ABORTED_MVCC_CONFLICT, fdriver.Invalid},
		{committerpb.Status_REJECTED_SNAPSHOT_IN_PROGRESS, fdriver.Invalid},
	}
	for _, tc := range tests {
		t.Run(tc.status.String(), func(t *testing.T) {
			t.Parallel()
			qs := newMockQueryService()
			qs.setTxStatus("tx1", int32(tc.status))

			code, msg, err := vault.NewVault(qs, nil).Status(context.Background(), "tx1")
			require.NoError(t, err)
			require.Equal(t, tc.want, code)
			require.Equal(t, tc.status.String(), msg)
		})
	}
}

func TestVaultX_StatusQueryError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	qs := newMockQueryService()
	qs.txStatusesErr = errors.New("simulated failure")
	v := vault.NewVault(qs, nil)

	code, _, err := v.Status(ctx, "tx1")
	require.ErrorContains(t, err, "failed to get transaction status for txID=tx1")
	require.ErrorContains(t, err, "simulated failure")
	require.Equal(t, fdriver.Unknown, code)

	_, err = v.Statuses(ctx, "tx1", "tx2")
	require.ErrorContains(t, err, "failed to get transaction statuses")
}

// The commit-pipeline methods (SetDiscarded/DiscardTx/CommitTX/Match/RWSExists) are unreachable in
// the fabricx wiring, which has no local commit pipeline. They panic if called, so that wiring the
// vault into a generic committer by mistake fails loudly rather than silently misbehaving.

func TestVaultX_SetDiscarded(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	require.PanicsWithValue(t,
		"fabricx vault: SetDiscarded called; fabricx has no local commit pipeline",
		func() { _ = v.SetDiscarded(ctx, "tx1", "test error") })
}

func TestVaultX_DiscardTx(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	require.PanicsWithValue(t,
		"fabricx vault: DiscardTx called; fabricx has no local commit pipeline",
		func() { _ = v.DiscardTx(ctx, "tx1", "discard reason") })
}

func TestVaultX_CommitTX(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	require.PanicsWithValue(t,
		"fabricx vault: CommitTX called; fabricx has no local commit pipeline",
		func() { _ = v.CommitTX(ctx, "tx1", 10, 5) })
}

func TestVaultX_InspectRWSet(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	// Create an RWSet and marshal it
	rws1, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	err = rws1.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)
	err = rws1.SetState(ctx, "ns2", "key2", []byte("value2"))
	require.NoError(t, err)

	bytes, err := rws1.Bytes()
	require.NoError(t, err)

	// Inspect with namespace filter
	rws2, err := v.InspectRWSet(ctx, bytes, "ns1")
	require.NoError(t, err)
	require.NotNil(t, rws2)

	// Should have ns1
	require.Equal(t, 1, rws2.NumWrites("ns1"))
	// Note: The marshaller may still include ns2 in the structure even with filtering
	// The important thing is that ns1 is present
}

func TestVaultX_RWSExists(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	// RWSExists has no error channel, so returning a value would be a misleading answer; it panics.
	require.PanicsWithValue(t,
		"fabricx vault: RWSExists called; fabricx has no local commit pipeline",
		func() { _ = v.RWSExists(ctx, "tx1") })
}

func TestVaultX_Match(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	// The vault retains no RWSet to match against, and Match is unreachable in the fabricx wiring,
	// so it panics — including for a txID whose RWSet was just created and marshalled.
	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	err = rws.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)

	bytes, err := rws.Bytes()
	require.NoError(t, err)

	require.PanicsWithValue(t,
		"fabricx vault: Match called; fabricx has no local commit pipeline",
		func() { _ = v.Match(ctx, "tx1", bytes) })
}

func TestVaultX_Close(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	// The vault holds no per-transaction state, so Close is a no-op that always succeeds.
	_, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	err = v.Close()
	require.NoError(t, err)
}

func TestRWSet_Operations(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("ns1", "existing", []byte("existing_value"), 1)

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	// Test Clear
	err = rws.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)
	require.Equal(t, 1, rws.NumWrites("ns1"))

	err = rws.Clear("ns1")
	require.NoError(t, err)
	require.Equal(t, 0, rws.NumWrites("ns1"))

	// Test DeleteState
	err = rws.SetState(ctx, "ns1", "key2", []byte("value2"))
	require.NoError(t, err)

	err = rws.DeleteState(ctx, "ns1", "key2")
	require.NoError(t, err)

	// Test Namespaces
	err = rws.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)
	err = rws.SetState(ctx, "ns2", "key2", []byte("value2"))
	require.NoError(t, err)

	namespaces := rws.Namespaces()
	require.Contains(t, namespaces, fdriver.Namespace("ns1"))
	require.Contains(t, namespaces, fdriver.Namespace("ns2"))

	// Test GetDirectState
	val, err := rws.GetDirectState(ctx, "ns1", "existing")
	require.NoError(t, err)
	require.Equal(t, []byte("existing_value"), val)

	// Test metadata operations
	metadata := fdriver.Metadata{"meta1": []byte("metavalue1")}
	err = rws.SetStateMetadata(ctx, "ns1", "key1", metadata)
	require.NoError(t, err)

	retrievedMeta, err := rws.GetStateMetadata(ctx, "ns1", "key1")
	require.NoError(t, err)
	require.Equal(t, metadata, retrievedMeta)
}

func TestRWSet_GetReadAt(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("value1"), 1)
	qs.setState("ns1", "key2", []byte("value2"), 2)

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	// Trigger reads
	_, err = rws.GetState(ctx, "ns1", "key1")
	require.NoError(t, err)
	_, err = rws.GetState(ctx, "ns1", "key2")
	require.NoError(t, err)

	// Test GetReadAt
	key, val, err := rws.GetReadAt(ctx, "ns1", 0)
	require.NoError(t, err)
	require.NotEmpty(t, key)
	require.NotNil(t, val)

	// Test out of bounds
	_, _, err = rws.GetReadAt(ctx, "ns1", 100)
	require.Error(t, err)
}

func TestRWSet_GetWriteAt(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	rws, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)

	err = rws.SetState(ctx, "ns1", "key1", []byte("value1"))
	require.NoError(t, err)

	// Test GetWriteAt
	key, val, err := rws.GetWriteAt("ns1", 0)
	require.NoError(t, err)
	require.Equal(t, "key1", key)
	require.Equal(t, []byte("value1"), val)

	// Test out of bounds
	_, _, err = rws.GetWriteAt("ns1", 100)
	require.Error(t, err)
}

// TestRWSet_ConcurrentBytes exercises many goroutines calling Bytes() on different RWSets created
// from the same vault. All those wrappers share the vault's single Marshaller, so before Bytes()
// stopped writing the marshaller's namespace-info through shared state, this raced. Run under
// -race, it fails on the old code and locks the fix in.
func TestRWSet_ConcurrentBytes(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	// Give the namespaces a non-default version so Bytes() builds a populated nsInfo map.
	qs.setState("_meta", "ns1", nil, 7)
	qs.setState("_meta", "ns2", nil, 9)

	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	const goroutines = 16
	// Assertions must not run off the test goroutine (require.* calls t.FailNow, which is only
	// valid from the goroutine running the test), so errors are collected and checked below.
	var eg errgroup.Group
	for g := range goroutines {
		eg.Go(func() error {
			// Each goroutine gets its own RWSet, but they all share v.marshaller.
			rws, err := v.NewRWSet(ctx, fdriver.TxID("tx"))
			if err != nil {
				return errors.Wrapf(err, "goroutine %d: NewRWSet", g)
			}
			// Vary the namespace per goroutine so the nsInfo maps differ between concurrent calls.
			ns := fdriver.Namespace("ns1")
			if g%2 == 0 {
				ns = "ns2"
			}
			if err := rws.SetState(ctx, ns, "key", []byte("value")); err != nil {
				return errors.Wrapf(err, "goroutine %d: SetState", g)
			}
			if _, err := rws.Bytes(); err != nil {
				return errors.Wrapf(err, "goroutine %d: Bytes", g)
			}
			return nil
		})
	}
	require.NoError(t, eg.Wait())
}

func TestRWSet_ConcurrentMutation(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	ctx := context.Background()

	rws, err := v.NewRWSet(ctx, fdriver.TxID("tx"))
	require.NoError(t, err)

	var eg errgroup.Group
	for g := range 16 {
		eg.Go(func() error {
			if g%2 == 0 {
				_ = rws.SetState(ctx, "ns1", "key", []byte("value"))
			} else {
				_, _ = rws.Bytes()
			}
			return nil
		})
	}
	require.NoError(t, eg.Wait())
}

// Once a namespace has been touched, serialization no longer depends on the query
// service, so it keeps working while the query service is failing.
func TestRWSet_Bytes_SucceedsWhenStateQueriesFail(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("_meta", "ns1", nil, 7)
	v := vault.NewVault(qs, nil)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(t, err)

	err = rws.SetState(t.Context(), "ns1", "key1", []byte("val1"))
	require.NoError(t, err)

	qs.getStatesErr = errors.New("simulated error")

	raw, err := rws.Bytes()
	require.NoError(t, err)
	require.NotEmpty(t, raw)
}

func TestRWSet_Bytes_EmptyNamespaces(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(t, err)

	_, err = rws.Bytes()
	require.NoError(t, err)
}

func TestRWSet_CacheInvalidation(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	qs.setState("_meta", "ns1", nil, 1)
	qs.setState("_meta", "ns2", nil, 1)
	qs.setState("ns1", "key1", []byte("val1"), 1)
	v := vault.NewVault(qs, nil)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(t, err)

	err = rws.SetState(t.Context(), "ns1", "key1", []byte("val2"))
	require.NoError(t, err)

	b1, err := rws.Bytes()
	require.NoError(t, err)

	// Serializing again returns the same bytes without re-marshalling.
	b2, err := rws.Bytes()
	require.NoError(t, err)
	require.Equal(t, b1, b2)

	// GetState adds to the read set, mutating the RWSet and invalidating the memoized bytes.
	qs.setState("ns2", "key2", []byte("val3"), 1)
	_, err = rws.GetState(t.Context(), "ns2", "key2")
	require.NoError(t, err)

	b3, err := rws.Bytes()
	require.NoError(t, err)
	require.NotEqual(t, b1, b3)
}

func TestRWSet_DefensiveCopy(t *testing.T) {
	t.Parallel()
	qs := newMockQueryService()
	v := vault.NewVault(qs, nil)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(t, err)

	err = rws.SetState(t.Context(), "ns1", "key1", []byte("val1"))
	require.NoError(t, err)

	b1, err := rws.Bytes()
	require.NoError(t, err)
	require.NotEmpty(t, b1)

	// Modify b1
	b1[0] ^= 0xFF

	b2, err := rws.Bytes()
	require.NoError(t, err)

	// They should not share the underlying slice memory
	require.NotEqual(t, b1, b2)
}

func BenchmarkRWSet_Bytes(b *testing.B) {
	qs := newMockQueryService()
	qs.setState("ns1", "key1", []byte("val1"), 1)
	v := vault.NewVault(qs, nil)
	rws, err := v.NewRWSet(context.Background(), "tx1")
	require.NoError(b, err)

	err = rws.SetState(b.Context(), "ns1", "key1", []byte("val1"))
	require.NoError(b, err)

	b.Run("Uncached", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			_ = rws.SetState(b.Context(), "ns1", "key1", []byte("val1"))
			b.StartTimer()
			_, _ = rws.Bytes()
		}
	})

	b.Run("Cached", func(b *testing.B) {
		b.ReportAllocs()
		// Populate cache once
		_, err := rws.Bytes()
		require.NoError(b, err)

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			// Repeated calls should hit cache and just copy slice
			_, _ = rws.Bytes()
		}
	})
}
