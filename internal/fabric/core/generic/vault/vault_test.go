/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	cdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver"
	fvault "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type testArtifactProvider struct {
	removeNils func([]cdriver.VaultRead) []cdriver.VaultRead
}

func (p *testArtifactProvider) RemoveNils(items []cdriver.VaultRead) []cdriver.VaultRead {
	return p.removeNils(items)
}

func (*testArtifactProvider) NewCachedVault(ddb driver.VaultStore) (*Vault[ValidationCode], error) {
	vaultLogger := logging.MustGetLogger()
	return New[ValidationCode](
		vaultLogger,
		fvault.NewCachedVault(ddb, 100),
		VCProvider,
		newVaultInterceptor,
		&populator{},
		&disabled.Provider{},
		&noop.TracerProvider{},
		&BlockTxIndexVersionBuilder{},
	), nil
}

func (*testArtifactProvider) NewNonCachedVault(ddb driver.VaultStore) (*Vault[ValidationCode], error) {
	return New[ValidationCode](
		logging.MustGetLogger(),
		fvault.NewCachedVault(ddb, 0),
		VCProvider,
		newVaultInterceptor,
		&populator{},
		&disabled.Provider{},
		&noop.TracerProvider{},
		&BlockTxIndexVersionBuilder{},
	), nil
}

func (*testArtifactProvider) NewMarshaller() Marshaller {
	return &marshaller{}
}

func newVaultInterceptor(
	logger Logger,
	ctx context.Context,
	rwSet ReadWriteSet,
	qe VersionedQueryExecutor,
	txidStore TxStatusStore,
	txid cdriver.TxID,
) TxInterceptor {
	return NewInterceptor[ValidationCode](
		logger,
		ctx,
		rwSet,
		qe,
		txidStore,
		txid,
		VCProvider,
		&marshaller{},
		&BlockTxIndexVersionComparator{},
	)
}

type populator struct {
	marshaller marshaller
}

func (p *populator) Populate(rwsetBytes []byte, namespaces ...cdriver.Namespace) (ReadWriteSet, error) {
	rwSet := EmptyRWSet()
	if err := p.marshaller.Append(&rwSet, rwsetBytes, namespaces...); err != nil {
		return ReadWriteSet{}, err
	}
	return rwSet, nil
}

type marshaller struct{}

func (*marshaller) Marshal(_ string, rws *ReadWriteSet) ([]byte, error) {
	return json.Marshal(rws)
}

func (*marshaller) Append(destination *ReadWriteSet, raw []byte, nss ...string) error {
	source := &ReadWriteSet{}
	err := json.Unmarshal(raw, source)
	if err != nil {
		return errors.Wrap(err, "provided invalid read-write set bytes, unmarshal failed")
	}

	namespaces := sets.New(nss...)

	// readset
	for ns, reads := range source.Reads {
		if len(nss) != 0 && !namespaces.Contains(ns) {
			continue
		}
		for s, position := range reads {
			v, in := destination.ReadSet.Get(ns, s)
			if in && !Equal(position, v) {
				return errors.Errorf("invalid read [%s:%s]: previous value returned at version [%v], current value at version [%v]", ns, s, position, v)
			}
			destination.ReadSet.Add(ns, s, position)
		}
	}
	destination.OrderedReads = source.OrderedReads

	// writeset
	for ns, writes := range source.Writes {
		if len(nss) != 0 && !namespaces.Contains(ns) {
			continue
		}
		for s, position := range writes {
			if destination.WriteSet.In(ns, s) {
				return errors.Errorf("duplicate write entry for key %s:%s", ns, s)
			}
			if err := destination.WriteSet.Add(ns, s, position); err != nil {
				return err
			}
		}
	}
	destination.OrderedWrites = source.OrderedWrites

	// meta writes
	for ns, writes := range source.MetaWrites {
		if len(nss) != 0 && !namespaces.Contains(ns) {
			continue
		}
		for s, position := range writes {
			if destination.MetaWriteSet.In(ns, s) {
				return errors.Errorf("duplicate metadata write entry for key %s:%s", ns, s)
			}
			if err := destination.MetaWriteSet.Add(ns, s, position); err != nil {
				return errors.Wrapf(err, "duplicate metadata write entry for key %s:%s", ns, s)
			}
		}
	}

	return nil
}

func TestMemory(t *testing.T) { //nolint:tparallel
	t.Parallel()
	artifactProvider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead { return items },
	}
	for _, c := range SingleDBCases { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			ddb, err := fvault.OpenMemoryVault(c.Name)
			require.NoError(t, err)
			require.NotNil(t, ddb)
			defer func() { _ = ddb.Close() }()
			c.Fn(xt, ddb, artifactProvider)
		})
	}

	for _, c := range DoubleDBCases { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			db1, err := fvault.OpenMemoryVault(c.Name)
			require.NoError(t, err)
			db2, err := fvault.OpenMemoryVault(c.Name)
			require.NoError(t, err)
			defer func() { _ = db1.Close() }()
			defer func() { _ = db2.Close() }()
			c.Fn(xt, db1, db2, artifactProvider)
		})
	}
}

func TestSqlite(t *testing.T) { //nolint:tparallel
	t.Parallel()
	artifactProvider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead {
			return slices.DeleteFunc(items, func(e cdriver.VaultRead) bool { return e.Raw == nil }) //nolint:govet
		},
	}

	for _, c := range SingleDBCases { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			ddb, err := fvault.OpenSqliteVault("node1", t.TempDir())
			require.NoError(t, err)
			defer func() { _ = ddb.Close() }()
			c.Fn(xt, ddb, artifactProvider)
		})
	}

	for _, c := range DoubleDBCases { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			db1, err := fvault.OpenSqliteVault("node1", t.TempDir())
			require.NoError(t, err)
			db2, err := fvault.OpenSqliteVault("node2", t.TempDir())
			require.NoError(t, err)
			defer func() { _ = db1.Close() }()
			defer func() { _ = db2.Close() }()
			c.Fn(xt, db1, db2, artifactProvider)
		})
	}
}

func TestPostgres(t *testing.T) { //nolint:tparallel
	t.Parallel()
	artifactProvider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead {
			return slices.DeleteFunc(items, func(e cdriver.VaultRead) bool { return e.Raw == nil }) //nolint:govet
		},
	}

	for _, c := range append(SingleDBCases, ReadCommittedDBCases...) { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			ddb, terminate, err := fvault.OpenPostgresVault("common-sdk-node1")
			require.NoError(t, err)
			defer func() { _ = ddb.Close() }()
			defer terminate()
			c.Fn(xt, ddb, artifactProvider)
		})
	}

	for _, c := range DoubleDBCases { //nolint:paralleltest
		t.Run(c.Name, func(xt *testing.T) {
			db1, terminate1, err := fvault.OpenPostgresVault("common-sdk-node1")
			require.NoError(t, err)
			db2, terminate2, err := fvault.OpenPostgresVault("common-sdk-node2")
			require.NoError(t, err)
			defer func() { _ = db1.Close() }()
			defer func() { _ = db2.Close() }()
			defer terminate1()
			defer terminate2()
			c.Fn(xt, db1, db2, artifactProvider)
		})
	}
}

// newMemoryVault builds a vault backed by an in-memory store, closed when the
// test finishes.
func newMemoryVault(t *testing.T) (*Vault[ValidationCode], driver.VaultStore) {
	t.Helper()

	ddb, err := fvault.OpenMemoryVault(t.Name())
	require.NoError(t, err)
	require.NotNil(t, ddb)
	t.Cleanup(func() { _ = ddb.Close() })

	provider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead { return items },
	}
	v, err := provider.NewNonCachedVault(ddb)
	require.NoError(t, err)

	return v, ddb
}

// failOnceStore fails the first Store call without touching the backing store,
// as an atomic store that rolled back would. Later calls reach the backing store.
type failOnceStore struct {
	driver.VaultStore
	failed atomic.Bool
}

func (f *failOnceStore) Store(ctx context.Context, txs ...cdriver.TxWrites) error {
	if f.failed.CompareAndSwap(false, true) {
		return errors.New("injected store failure")
	}
	return f.VaultStore.Store(ctx, txs...)
}

// TestVaultRWSExists reports whether an interceptor is currently registered
// for a transaction.
func TestVaultRWSExists(t *testing.T) {
	t.Parallel()

	v, _ := newMemoryVault(t)
	ctx := t.Context()

	require.False(t, v.RWSExists(ctx, "tx1"), "no interceptor registered yet")

	_, err := v.NewRWSet(ctx, "tx1")
	require.NoError(t, err)
	require.True(t, v.RWSExists(ctx, "tx1"))

	require.False(t, v.RWSExists(ctx, "other"), "unrelated transactions are unaffected")

	// Unmapping is refused while the interceptor is still open.
	_, err = v.UnmapInterceptor("tx1")
	require.ErrorIs(t, err, ErrRWSetOpen)
	require.True(t, v.RWSExists(ctx, "tx1"))

	rws, err := v.NewRWSet(ctx, "tx2")
	require.NoError(t, err)
	rws.Done()

	unmapped, err := v.UnmapInterceptor("tx2")
	require.NoError(t, err)
	require.NotNil(t, unmapped)
	require.False(t, v.RWSExists(ctx, "tx2"), "unmapping a closed interceptor removes it")

	_, err = v.UnmapInterceptor("absent")
	require.ErrorContains(t, err, "could not be found")
}

// TestVaultNewRWSetWithIsolationLevel checks the explicit-isolation entry point
// registers an interceptor the same way NewRWSet does.
func TestVaultNewRWSetWithIsolationLevel(t *testing.T) {
	t.Parallel()

	v, _ := newMemoryVault(t)
	ctx := t.Context()

	rws, err := v.NewRWSetWithIsolationLevel(ctx, "tx1", dbdriver.LevelDefault)
	require.NoError(t, err)
	require.NotNil(t, rws)
	require.True(t, v.RWSExists(ctx, "tx1"))

	_, err = v.NewRWSetWithIsolationLevel(ctx, "tx1", dbdriver.LevelDefault)
	require.Error(t, err, "a second rwset for the same transaction is rejected")
}

// TestVaultSetStatusAndStatuses round-trips validation codes through the store.
func TestVaultSetStatusAndStatuses(t *testing.T) {
	t.Parallel()

	v, _ := newMemoryVault(t)
	ctx := t.Context()

	require.NoError(t, v.SetStatus(ctx, "tx1", valid))
	require.NoError(t, v.SetStatus(ctx, "tx2", invalid))

	code, _, err := v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, valid, code)

	statuses, err := v.Statuses(ctx, "tx1", "tx2")
	require.NoError(t, err)
	require.Len(t, statuses, 2)

	byTxID := map[cdriver.TxID]cdriver.TxValidationStatus[ValidationCode]{}
	for _, s := range statuses {
		byTxID[s.TxID] = s
	}
	require.Equal(t, valid, byTxID["tx1"].ValidationCode)
	require.Equal(t, invalid, byTxID["tx2"].ValidationCode)
}

// TestVaultStatusesEmpty checks querying no transactions is not an error.
func TestVaultStatusesEmpty(t *testing.T) {
	t.Parallel()

	v, _ := newMemoryVault(t)

	statuses, err := v.Statuses(t.Context())
	require.NoError(t, err)
	require.Empty(t, statuses)
}

// TestVaultSetDiscarded marks a transaction invalid and records the reason.
func TestVaultSetDiscarded(t *testing.T) {
	t.Parallel()

	v, _ := newMemoryVault(t)
	ctx := t.Context()

	require.NoError(t, v.SetDiscarded(ctx, "tx1", "conflicting write"))

	code, message, err := v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, invalid, code)
	require.Equal(t, "conflicting write", message)

	statuses, err := v.Statuses(ctx, "tx1")
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	require.Equal(t, "conflicting write", statuses[0].Message)
}

// TestVaultClose closes the underlying store.
func TestVaultClose(t *testing.T) {
	t.Parallel()

	ddb, err := fvault.OpenMemoryVault(t.Name())
	require.NoError(t, err)

	provider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead { return items },
	}
	v, err := provider.NewNonCachedVault(ddb)
	require.NoError(t, err)

	require.NoError(t, v.Close())
}

// TestCommitTX_StoreFailureLeavesNoWrites checks that a commit whose Store call
// fails leaves no writes and does not mark the tx valid, and that committing the
// rebuilt rwset again on a healthy store gives the same states and status as a
// single clean commit.
func TestCommitTX_StoreFailureLeavesNoWrites(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	const ns = "ns"

	writeTx := func(v *Vault[ValidationCode]) {
		rws, err := v.NewRWSet(ctx, "tx1")
		require.NoError(t, err)
		require.NoError(t, rws.SetState(ns, "k1", []byte("v1")))
		require.NoError(t, rws.SetState(ns, "k2", []byte("v2")))
		rws.Done()
	}

	// in-memory stores share one SQLite database and are kept apart by name;
	// the suffix keeps this store's tables apart from the clean vault below
	ddb, err := fvault.OpenMemoryVault(t.Name() + "-failing")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ddb.Close() })
	provider := &testArtifactProvider{
		removeNils: func(items []cdriver.VaultRead) []cdriver.VaultRead { return items },
	}
	v, err := provider.NewNonCachedVault(&failOnceStore{VaultStore: ddb})
	require.NoError(t, err)

	// failed commit
	writeTx(v)
	err = v.CommitTX(ctx, "tx1", 1, 0)
	require.ErrorContains(t, err, "injected store failure")

	itr, err := ddb.GetAllStates(ctx, ns)
	require.NoError(t, err)
	states, err := iterators.ReadAllValues(itr)
	require.NoError(t, err)
	require.Empty(t, states, "a failed commit leaves no writes")

	vcode, _, err := v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.NotEqual(t, valid, vcode, "a failed commit does not mark the tx valid")

	// retry on a healthy store; the failed commit already unmapped the rwset
	writeTx(v)
	err = v.CommitTX(ctx, "tx1", 1, 0)
	require.NoError(t, err)

	vcode, _, err = v.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, valid, vcode, "the retried commit marks the tx valid")

	// reference: the same tx committed once, at the same block and index
	clean, cleanDB := newMemoryVault(t)
	writeTx(clean)
	require.NoError(t, clean.CommitTX(ctx, "tx1", 1, 0))

	cleanCode, _, err := clean.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, cleanCode, vcode, "retry and clean commit give the same status")

	compare(t, ns, cleanDB, ddb)
}
