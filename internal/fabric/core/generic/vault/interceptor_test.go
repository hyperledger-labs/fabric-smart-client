/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/vault/fake"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestConcurrency(t *testing.T) {
	t.Parallel()
	qe := fake.NewQE()
	idsr := fake.TxStatusStore{}

	i := newVaultInterceptor(logging.MustGetLogger(), driver.EmptyRWSet(), qe, idsr, "1")
	s, err := i.GetState(t.Context(), "ns", "key")
	require.NoError(t, err)
	require.Equal(t, qe.State.Raw, s, "with no opts, getstate should return the FromStorage value (query executor)")

	md, err := i.GetStateMetadata(t.Context(), "ns", "key")
	require.NoError(t, err)
	require.Equal(t, qe.Metadata, md, "with no opts, GetStateMetadata should return the FromStorage value (query executor)")

	s, err = i.GetState(t.Context(), "ns", "key", driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, qe.State.Raw, s, "FromBoth should fallback to FromStorage with empty rwset")

	md, err = i.GetStateMetadata(t.Context(), "ns", "key", driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, qe.Metadata, md, "FromBoth should fallback to FromStorage with empty rwset")

	s, err = i.GetState(t.Context(), "ns", "key", driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte(nil), s, "FromIntermediate should return empty result from empty rwset")

	md, err = i.GetStateMetadata(t.Context(), "ns", "key", driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, md, "FromIntermediate should return empty result from empty rwset")

	// Done in parallel
	wg := sync.WaitGroup{}
	wg.Add(3)
	f := func() {
		i.Done()
		wg.Done()
	}
	go f()
	go f()
	go f()
	wg.Wait()

	_, err = i.GetState(t.Context(), "ns", "key")
	require.Error(t, err, "this instance was closed")
}

func TestAddReadAt(t *testing.T) {
	t.Parallel()
	qe := fake.QE{}
	idsr := fake.TxStatusStore{}
	i := newVaultInterceptor(logging.MustGetLogger(), driver.EmptyRWSet(), qe, idsr, "1")

	require.NoError(t, i.AddReadAt(t.Context(), "ns", "key", []byte("version")))
	require.Len(t, i.RWs().Reads, 1)
	require.Equal(t, []byte("version"), i.RWs().Reads["ns"]["key"])
}

// failingQE is a VersionedQueryExecutor whose every call fails, so the error
// paths the passing fake cannot reach become testable.
type failingQE struct {
	doneErr bool
}

func (failingQE) GetStateMetadata(context.Context, driver.Namespace, driver.PKey) (driver.Metadata, driver.RawVersion, error) {
	return nil, nil, errors.New("query executor unavailable")
}

func (failingQE) GetState(context.Context, driver.Namespace, driver.PKey) (*driver.VaultRead, error) {
	return nil, errors.New("query executor unavailable")
}

func (q failingQE) Done() error {
	if q.doneErr {
		return errors.New("close failed")
	}
	return nil
}

// staleQE returns a version that never matches what the read set recorded, so
// the version-comparison branches are reachable.
type staleQE struct{}

func (staleQE) GetStateMetadata(context.Context, driver.Namespace, driver.PKey) (driver.Metadata, driver.RawVersion, error) {
	return map[string][]byte{"md": []byte("meta")}, []byte("stale-version"), nil
}

func (staleQE) GetState(_ context.Context, _ driver.Namespace, pkey driver.PKey) (*driver.VaultRead, error) {
	return &driver.VaultRead{Key: pkey, Raw: []byte("raw"), Version: []byte("stale-version")}, nil
}

func (staleQE) Done() error { return nil }

// nilStateQE reports a key that is absent from storage.
type nilStateQE struct{}

func (nilStateQE) GetStateMetadata(context.Context, driver.Namespace, driver.PKey) (driver.Metadata, driver.RawVersion, error) {
	return nil, nil, nil
}

func (nilStateQE) GetState(context.Context, driver.Namespace, driver.PKey) (*driver.VaultRead, error) {
	return nil, nil
}

func (nilStateQE) Done() error { return nil }

type ctxKey struct{}

// ctxQE records the context of the last GetState call.
type ctxQE struct {
	staleQE
	got context.Context
}

func (q *ctxQE) GetState(ctx context.Context, _ driver.Namespace, pkey driver.PKey) (*driver.VaultRead, error) {
	q.got = ctx
	return &driver.VaultRead{Key: pkey, Version: []byte("v1")}, nil
}

// TestInterceptorIsValidUsesContext checks that IsValid reads storage under the
// caller's context, so it keeps the caller's cancellation and trace.
func TestInterceptorIsValidUsesContext(t *testing.T) {
	t.Parallel()

	qe := &ctxQE{}
	ctx := context.WithValue(t.Context(), ctxKey{}, "caller")
	i := NewInterceptor(logging.MustGetLogger(), driver.EmptyRWSet(), qe, fake.TxStatusStore{}, "tx1", VCProvider, &marshaller{}, &BlockTxIndexVersionComparator{})
	require.NoError(t, i.AddReadAt(ctx, "ns", "k1", []byte("v1")))

	require.NoError(t, i.IsValid(ctx))
	require.NotNil(t, qe.got)
	require.Equal(t, "caller", qe.got.Value(ctxKey{}))
}

// TestInterceptorIsValidAbsentKey checks that a key absent from storage has no version:
// a read of an absent key stays valid, and a read of a key that has since been deleted is
// invalid. Neither may panic.
func TestInterceptorIsValidAbsentKey(t *testing.T) {
	t.Parallel()

	absent := newTestInterceptor(nilStateQE{})
	require.NoError(t, absent.AddReadAt(t.Context(), "ns", "k1", nil))
	require.NoError(t, absent.IsValid(t.Context()), "a key read while absent is still absent")

	deleted := newTestInterceptor(nilStateQE{})
	require.NoError(t, deleted.AddReadAt(t.Context(), "ns", "k1", []byte("recorded-version")))
	require.ErrorContains(t, deleted.IsValid(t.Context()), "invalid read")
}

func newTestInterceptor(qe VersionedQueryExecutor) *Interceptor {
	return NewInterceptor(
		logging.MustGetLogger(),
		driver.EmptyRWSet(),
		qe,
		fake.TxStatusStore{},
		"tx1",
		VCProvider,
		&marshaller{},
		&BlockTxIndexVersionComparator{},
	)
}

// TestInterceptorClosedRejectsCalls checks every entry point that guards on
// IsClosed refuses once Done has run.
func TestInterceptorClosedRejectsCalls(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())
	i.Done()
	require.True(t, i.IsClosed())

	require.ErrorContains(t, i.Clear("ns"), "this instance was closed")

	_, err := i.GetReadKeyAt("ns", 0)
	require.ErrorContains(t, err, "this instance was closed")

	_, err = i.GetReadVersion("ns", "k1")
	require.ErrorContains(t, err, "this instance was closed")

	_, _, err = i.GetReadAt(t.Context(), "ns", 0)
	require.ErrorContains(t, err, "this instance was closed")

	errs := i.SetStateMetadatas(t.Context(), "ns", map[driver.PKey]driver.Metadata{"k1": {"md": []byte("v")}})
	require.Len(t, errs, 1)
	require.ErrorContains(t, errs["k1"], "this instance was closed")

	_, err = i.GetDirectState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "this instance was closed")
}

// TestInterceptorClear empties every namespace-scoped set while the
// interceptor is open.
func TestInterceptorClear(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())
	require.NoError(t, i.SetState(t.Context(), "ns", "k1", []byte("v1")))
	require.NoError(t, i.SetStateMetadata(t.Context(), "ns", "k1", map[string][]byte{"md": []byte("m")}))
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", nil))

	require.NoError(t, i.Clear("ns"))

	require.False(t, i.rws.WriteSet.In("ns", "k1"))
	require.False(t, i.rws.MetaWriteSet.In("ns", "k1"))
	_, in := i.rws.ReadSet.Get("ns", "k1")
	require.False(t, in)
}

// TestInterceptorGetReadKeyAt covers both branches while open.
func TestInterceptorGetReadKeyAt(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", nil))

	key, err := i.GetReadKeyAt("ns", 0)
	require.NoError(t, err)
	require.Equal(t, "k1", key)

	_, err = i.GetReadKeyAt("ns", 1)
	require.ErrorContains(t, err, "no read at position 1 for namespace ns")
}

func TestInterceptorGetReadVersion(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", []byte("v1")))

	version, err := i.GetReadVersion("ns", "k1")
	require.NoError(t, err)
	require.Equal(t, driver.RawVersion("v1"), version)

	_, err = i.GetReadVersion("ns", "k2")
	require.ErrorContains(t, err, "no read of key k2 for namespace ns")
}

// TestInterceptorSetStateMetadatas applies every entry and reports no errors
// on the happy path.
func TestInterceptorSetStateMetadatas(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())

	errs := i.SetStateMetadatas(t.Context(), "ns", map[driver.PKey]driver.Metadata{
		"k1": {"md": []byte("v1")},
		"k2": {"md": []byte("v2")},
	})
	require.Empty(t, errs)
	require.True(t, i.rws.MetaWriteSet.In("ns", "k1"))
	require.True(t, i.rws.MetaWriteSet.In("ns", "k2"))
}

// TestInterceptorGetStateOptErrors covers the option-validation branches
// shared by GetState and GetStateMetadata.
func TestInterceptorGetStateOptErrors(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())

	_, err := i.GetState(t.Context(), "ns", "k1", driver.FromStorage, driver.FromIntermediate)
	require.ErrorContains(t, err, "a single getoption is supported")

	_, err = i.GetStateMetadata(t.Context(), "ns", "k1", driver.FromStorage, driver.FromIntermediate)
	require.ErrorContains(t, err, "a single getoption is supported")

	_, err = i.GetState(t.Context(), "ns", "k1", driver.GetStateOpt(99))
	require.ErrorContains(t, err, "invalid get option")

	_, err = i.GetStateMetadata(t.Context(), "ns", "k1", driver.GetStateOpt(99))
	require.ErrorContains(t, err, "invalid get option")
}

// TestInterceptorQueryExecutorErrors checks failures from the query executor
// propagate rather than being swallowed.
func TestInterceptorQueryExecutorErrors(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(failingQE{})
	// IsValid only consults the query executor for keys already in the read
	// set, so record one before asserting it surfaces the failure.
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", []byte("recorded-version")))

	_, err := i.GetState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "query executor unavailable")

	_, err = i.GetStateMetadata(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "query executor unavailable")

	_, err = i.GetDirectState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "query executor unavailable")

	require.ErrorContains(t, i.IsValid(t.Context()), "query executor unavailable")

	// GetReadAt resolves the key from the read set and then reads through to
	// storage, so a failing executor surfaces on the second step.
	_, _, err = i.GetReadAt(t.Context(), "ns", 0)
	require.ErrorContains(t, err, "query executor unavailable")
}

// TestInterceptorGetDirectState returns the raw value straight from storage,
// bypassing the read set.
func TestInterceptorGetDirectState(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())

	val, err := i.GetDirectState(t.Context(), "ns", "k1")
	require.NoError(t, err)
	require.Equal(t, []byte("raw"), val)

	_, in := i.rws.ReadSet.Get("ns", "k1")
	require.False(t, in, "a direct read must not be recorded in the read set")
}

// TestInterceptorVersionMismatch checks a read recorded at one version and
// then re-read at another is rejected rather than silently accepted, and that
// IsValid's error carries the versions but not the value.
func TestInterceptorVersionMismatch(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(staleQE{})
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", []byte("recorded-version")))

	_, err := i.GetState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "invalid read")

	_, err = i.GetStateMetadata(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "invalid metadata read")

	// IsValid reports both versions, never the value the vault holds.
	err = i.IsValid(t.Context())
	require.EqualError(t, err, fmt.Sprintf("invalid read [ns:k1]: vault at version [%v], read-write set at version [%v]",
		[]byte("stale-version"), []byte("recorded-version")))
	require.NotContains(t, err.Error(), fmt.Sprintf("%d", []byte("raw")))
}

// TestInterceptorGetStateMissingKey checks an absent key reads as empty and
// still records the read.
func TestInterceptorGetStateMissingKey(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(nilStateQE{})

	val, err := i.GetState(t.Context(), "ns", "absent")
	require.NoError(t, err)
	require.Empty(t, val)

	_, in := i.rws.ReadSet.Get("ns", "absent")
	require.True(t, in, "a miss is still a read and must be recorded")
}

// TestInterceptorIsValidWithoutQueryExecutor treats a write-only interceptor
// as trivially valid, and rejects every read that needs the query executor.
func TestInterceptorIsValidWithoutQueryExecutor(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(nil)
	require.NoError(t, i.IsValid(t.Context()))

	_, err := i.GetState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "this instance is write only")

	_, err = i.GetStateMetadata(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "this instance is write only")

	_, err = i.GetDirectState(t.Context(), "ns", "k1")
	require.ErrorContains(t, err, "this instance is write only")
}

// TestInterceptorEquals covers comparison against another interceptor, against
// an inspector, and against an unsupported type.
func TestInterceptorEquals(t *testing.T) {
	t.Parallel()

	build := func() *Interceptor {
		i := newTestInterceptor(fake.NewQE())
		require.NoError(t, i.SetState(t.Context(), "ns", "k1", []byte("v1")))
		return i
	}

	a, b := build(), build()
	require.NoError(t, a.Equals(b))

	other := newTestInterceptor(fake.NewQE())
	require.NoError(t, other.SetState(t.Context(), "ns", "k1", []byte("different")))
	require.ErrorContains(t, a.Equals(other), "writes do not match")

	inspector := &Inspector{Rws: driver.EmptyRWSet()}
	require.NoError(t, inspector.Rws.WriteSet.Add("ns", "k1", []byte("v1")))
	require.NoError(t, a.Equals(inspector))

	require.EqualError(t, a.Equals("not an rwset"), "cannot compare to a value of type [string]")

	// A mismatch in any of the three sets is reported against that set.
	readMismatch := newTestInterceptor(fake.NewQE())
	require.NoError(t, readMismatch.SetState(t.Context(), "ns", "k1", []byte("v1")))
	require.NoError(t, readMismatch.AddReadAt(t.Context(), "ns", "k1", []byte("version")))
	require.ErrorContains(t, a.Equals(readMismatch), "reads do not match")

	metaMismatch := newTestInterceptor(fake.NewQE())
	require.NoError(t, metaMismatch.SetState(t.Context(), "ns", "k1", []byte("v1")))
	require.NoError(t, metaMismatch.SetStateMetadata(t.Context(), "ns", "k1", map[string][]byte{"md": []byte("m")}))
	require.ErrorContains(t, a.Equals(metaMismatch), "meta writes do not match")

	// The same three comparisons run against an Inspector.
	inspectorReads := &Inspector{Rws: driver.EmptyRWSet()}
	require.NoError(t, inspectorReads.Rws.WriteSet.Add("ns", "k1", []byte("v1")))
	inspectorReads.Rws.ReadSet.Add("ns", "k1", []byte("version"))
	require.ErrorContains(t, a.Equals(inspectorReads), "reads do not match")

	inspectorWrites := &Inspector{Rws: driver.EmptyRWSet()}
	require.NoError(t, inspectorWrites.Rws.WriteSet.Add("ns", "k1", []byte("different")))
	require.ErrorContains(t, a.Equals(inspectorWrites), "writes do not match")

	inspectorMeta := &Inspector{Rws: driver.EmptyRWSet()}
	require.NoError(t, inspectorMeta.Rws.WriteSet.Add("ns", "k1", []byte("v1")))
	require.NoError(t, inspectorMeta.Rws.MetaWriteSet.Add("ns", "k1", map[string][]byte{"md": []byte("m")}))
	require.ErrorContains(t, a.Equals(inspectorMeta), "meta writes do not match")
}

// TestInterceptorReopen checks Done then Reopen restores a usable interceptor,
// and that reopening an open one is rejected.
func TestInterceptorReopen(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(fake.NewQE())
	require.ErrorContains(t, i.Reopen(fake.NewQE()), "already open")

	i.Done()
	require.True(t, i.IsClosed())

	require.NoError(t, i.Reopen(fake.NewQE()))
	require.False(t, i.IsClosed())

	_, err := i.GetState(t.Context(), "ns", "k1")
	require.NoError(t, err, "a reopened interceptor must serve reads again")
}

// TestInterceptorDoneIsIdempotent checks repeated Done calls are safe, and
// that a failing query executor close is logged rather than propagated.
func TestInterceptorDoneIsIdempotent(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(failingQE{doneErr: true})

	require.NotPanics(t, i.Done)
	require.True(t, i.IsClosed())

	require.NotPanics(t, i.Done)
	require.True(t, i.IsClosed())
}

// notFoundQE reports every key as absent the way the SQL vault reader does:
// GetState resolves through iterators.GetUnique, whose Next returns the zero
// *driver.VaultRead and a nil error once the iterator is exhausted.
type notFoundQE struct{ VersionedQueryExecutor }

func (notFoundQE) GetState(context.Context, driver.Namespace, driver.PKey) (*driver.VaultRead, error) {
	return nil, nil
}

// TestInterceptorGetDirectStateNotFound checks an absent key is reported as a
// nil value rather than dereferenced, as GetState's FromStorage option does.
func TestInterceptorGetDirectStateNotFound(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(notFoundQE{})

	val, err := i.GetDirectState(t.Context(), "ns", "missing")
	require.NoError(t, err)
	require.Nil(t, val)

	_, in := i.rws.ReadSet.Get("ns", "missing")
	require.False(t, in, "a direct read must not be recorded in the read set")
}

// TestInterceptorGetStateNotFound pins the same behaviour on the FromStorage
// path that GetDirectState is aligned with.
func TestInterceptorGetStateNotFound(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(notFoundQE{})

	val, err := i.GetState(t.Context(), "ns", "missing", driver.FromStorage)
	require.NoError(t, err)
	require.Nil(t, val)
}

// cancellableQE fails a read once its context is done, as the SQL stores do.
type cancellableQE struct{ staleQE }

func (q cancellableQE) GetState(ctx context.Context, ns driver.Namespace, pkey driver.PKey) (*driver.VaultRead, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return q.staleQE.GetState(ctx, ns, pkey)
}

func (q cancellableQE) GetStateMetadata(ctx context.Context, ns driver.Namespace, pkey driver.PKey) (driver.Metadata, driver.RawVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return q.staleQE.GetStateMetadata(ctx, ns, pkey)
}

// TestInterceptorReadsHonorCancelledContext checks that every read of the interceptor reaches
// storage under the caller's context, so a cancelled context fails it.
func TestInterceptorReadsHonorCancelledContext(t *testing.T) {
	t.Parallel()

	i := newTestInterceptor(cancellableQE{})
	require.NoError(t, i.AddReadAt(t.Context(), "ns", "k1", []byte("stale-version")))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := i.GetState(cancelled, "ns", "k2")
	require.ErrorIs(t, err, context.Canceled, "GetState")
	_, err = i.GetStateMetadata(cancelled, "ns", "k2")
	require.ErrorIs(t, err, context.Canceled, "GetStateMetadata")
	_, err = i.GetDirectState(cancelled, "ns", "k2")
	require.ErrorIs(t, err, context.Canceled, "GetDirectState")
	_, _, err = i.GetReadAt(cancelled, "ns", 0)
	require.ErrorIs(t, err, context.Canceled, "GetReadAt")
	require.ErrorIs(t, i.IsValid(cancelled), context.Canceled, "IsValid")
}
