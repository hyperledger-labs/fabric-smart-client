/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/compose"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/proto"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type ValidationCode = int

const (
	_ ValidationCode = iota
	valid
	invalid
	busy
	unknown
)

var VCProvider = driver.NewValidationCodeProvider(map[ValidationCode]driver.TxStatusCode{
	valid:   driver.TxStatusValid,
	invalid: driver.TxStatusInvalid,
	busy:    driver.TxStatusBusy,
	unknown: driver.TxStatusUnknown,
})

type artifactsProvider interface {
	NewCachedVault(ddb driver.VaultStore) (*Vault, error)
	NewNonCachedVault(ddb driver.VaultStore) (*Vault, error)
	NewMarshaller() Marshaller
	RemoveNils(items []driver.VaultRead) []driver.VaultRead
}

var SingleDBCases = []struct {
	Name string
	Fn   func(*testing.T, driver.VaultStore, artifactsProvider)
}{
	{"Merge", TTestMerge},
	{"Inspector", TTestInspector},
	{"InterceptorErr", TTestInterceptorErr},
	{"InterceptorConcurrency", TTestInterceptorConcurrency},
	{"QueryExecutor", TTestQueryExecutor},
	{"ShardLikeCommit", TTestShardLikeCommit},
	{"VaultErr", TTestVaultErr},
	{"KeyEncoding", TTestKeyEncoding},
	{"LateReplicaCommit", TTestLateReplicaCommit},
	{"StoreSkipsValidTx", TTestStoreSkipsValidTx},
	{"LateRWSetKeepsValid", TTestLateRWSetKeepsValid},
}

var ReadCommittedDBCases = []struct {
	Name string
	Fn   func(*testing.T, driver.VaultStore, artifactsProvider)
}{
	{"InterceptorConcurrencyNoConsistency", TTestInterceptorConcurrencyNoConsistency},
}

var DoubleDBCases = []struct {
	Name string
	Fn   func(*testing.T, driver.VaultStore, driver.VaultStore, artifactsProvider)
}{
	{"Run", TTestRun},
}

func TTestInterceptorErr(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	vault1, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	rws, err := vault1.NewRWSet(context.Background(), "txid")
	require.NoError(t, err)

	_, err = rws.GetState(t.Context(), "foo", "bar", 15)
	require.EqualError(t, err, "invalid get option [15]")
	_, err = rws.GetState(t.Context(), "foo", "bar", 15, 16)
	require.EqualError(t, err, "a single getoption is supported, 2 provided")

	_, err = rws.GetStateMetadata(t.Context(), "foo", "bar", 15)
	require.EqualError(t, err, "invalid get option [15]")
	_, err = rws.GetStateMetadata(t.Context(), "foo", "bar", 15, 16)
	require.EqualError(t, err, "a single getoption is supported, 2 provided")

	rws.Done()

	_, err = rws.GetStateMetadata(t.Context(), "foo", "bar")
	require.EqualError(t, err, "this instance was closed")
	_, err = rws.GetState(t.Context(), "foo", "bar")
	require.EqualError(t, err, "this instance was closed")
	err = rws.SetState(t.Context(), "foo", "bar", []byte("whocares"))
	require.EqualError(t, err, "this instance was closed")
	err = rws.SetStateMetadata(t.Context(), "foo", "bar", nil)
	require.EqualError(t, err, "this instance was closed")
	err = rws.DeleteState(t.Context(), "foo", "bar")
	require.EqualError(t, err, "this instance was closed")
	_, _, err = rws.GetReadAt(t.Context(), "foo", 12312)
	require.EqualError(t, err, "this instance was closed")
	_, _, err = rws.GetWriteAt("foo", 12312)
	require.EqualError(t, err, "this instance was closed")
	err = rws.AppendRWSet([]byte("foo"))
	require.EqualError(t, err, "this instance was closed")

	rws.Done()
	rws, err = vault1.NewRWSet(context.Background(), "validtxid")
	require.NoError(t, err)
	rws.Done()
	err = vault1.CommitTX(context.TODO(), "validtxid", 2, 3)
	require.NoError(t, err)
	rws, err = vault1.NewRWSet(context.Background(), "validtxid")
	require.NoError(t, err)
	rws.Done()
}

func TTestInterceptorConcurrency(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	k := "key1"

	vault1, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	rws, err := vault1.NewRWSet(context.Background(), "txid")
	require.NoError(t, err)

	v, err := rws.GetState(t.Context(), ns, k)
	require.NoError(t, err)
	require.Nil(t, v)

	go func() {
		time.Sleep(2 * time.Second)
		rws.Done()
	}()

	err = ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k: {Raw: []byte("val"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}})
	require.NoError(t, err)

	state, err := ddb.GetState(context.Background(), ns, k)
	require.NoError(t, err)
	require.Equal(t, []byte("val"), state.Raw)
}

func TTestInterceptorConcurrencyNoConsistency(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	k := "key1"
	mk := "metakey1"

	vault1, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	rws, err := vault1.NewRWSetWithIsolationLevel(context.Background(), "txid", dbdriver.LevelReadUncommitted)
	require.NoError(t, err)

	v, err := rws.GetState(t.Context(), ns, k)
	require.NoError(t, err)
	require.Nil(t, v)

	err = ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k: {Raw: []byte("val"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}})
	require.NoError(t, err)

	_, _, err = rws.GetReadAt(t.Context(), ns, 0)
	require.EqualError(t, err, "invalid read [namespace:key1]: previous value returned at version [[]], current value at version [[0 0 0 35 0 0 0 1]]")

	_, err = rws.GetState(t.Context(), ns, k)
	require.EqualError(t, err, "invalid read [namespace:key1]: previous value returned at version [[]], current value at version [[0 0 0 35 0 0 0 1]]")

	mv, err := rws.GetStateMetadata(t.Context(), ns, mk)
	require.NoError(t, err)
	require.Nil(t, mv)

	err = ddb.Store(context.Background(), driver.TxWrites{MetaWrites: driver.VaultMetaWrites{
		ns: map[driver.PKey]driver.VaultMetadataValue{
			mk: {
				Version:  versionBlockTxNumToBytes(36, 1),
				Metadata: map[string][]byte{"k": []byte("v")},
			},
		},
	}})
	require.NoError(t, err)

	_, err = rws.GetStateMetadata(t.Context(), ns, mk)
	require.EqualError(t, err, "invalid metadata read: previous value returned at version [[]], current value at version [[0 0 0 36 0 0 0 1]]")
}

func TTestQueryExecutor(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"

	aVault, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)

	err = ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			"k2":   {Raw: []byte("k2_value"), Version: versionBlockTxNumToBytes(35, 1)},
			"k3":   {Raw: []byte("k3_value"), Version: versionBlockTxNumToBytes(35, 2)},
			"k1":   {Raw: []byte("k1_value"), Version: versionBlockTxNumToBytes(35, 3)},
			"k111": {Raw: []byte("k111_value"), Version: versionBlockTxNumToBytes(35, 4)},
		},
	}})
	require.NoError(t, err)

	qe, err := aVault.NewQueryExecutor(context.Background())
	require.NoError(t, err)

	v, err := qe.GetState(context.Background(), ns, "k1")
	require.NoError(t, err)
	require.Equal(t, []byte("k1_value"), v.Raw)
	v, err = qe.GetState(context.Background(), ns, "barfobarfs")
	require.NoError(t, err)
	require.Nil(t, v)

	itr, err := qe.GetStateRange(context.Background(), ns, "", "")
	require.NoError(t, err)
	res, err := iterators.ReadAllValues(itr)
	require.NoError(t, err)
	require.Len(t, res, 4)
	require.Equal(t, []driver.VaultRead{
		{Key: "k1", Raw: []byte("k1_value"), Version: versionBlockTxNumToBytes(35, 3)},
		{Key: "k111", Raw: []byte("k111_value"), Version: versionBlockTxNumToBytes(35, 4)},
		{Key: "k2", Raw: []byte("k2_value"), Version: versionBlockTxNumToBytes(35, 1)},
		{Key: "k3", Raw: []byte("k3_value"), Version: versionBlockTxNumToBytes(35, 2)},
	}, res)

	itr, err = ddb.GetStateRange(context.Background(), ns, "k1", "k3")
	require.NoError(t, err)
	res, err = iterators.ReadAllValues(itr)
	require.NoError(t, err)
	require.Len(t, res, 3)
	require.Equal(t, []driver.VaultRead{
		{Key: "k1", Raw: []byte("k1_value"), Version: versionBlockTxNumToBytes(35, 3)},
		{Key: "k111", Raw: []byte("k111_value"), Version: versionBlockTxNumToBytes(35, 4)},
		{Key: "k2", Raw: []byte("k2_value"), Version: versionBlockTxNumToBytes(35, 1)},
	}, res)

	itr, err = ddb.GetStates(context.Background(), ns, "k1", "k2", "k111")
	require.NoError(t, err)
	res, err = iterators.ReadAllValues(itr)
	require.NoError(t, err)
	require.Len(t, res, 3)
	require.ElementsMatch(t, []driver.VaultRead{
		{Key: "k1", Raw: []byte("k1_value"), Version: versionBlockTxNumToBytes(35, 3)},
		{Key: "k2", Raw: []byte("k2_value"), Version: versionBlockTxNumToBytes(35, 1)},
		{Key: "k111", Raw: []byte("k111_value"), Version: versionBlockTxNumToBytes(35, 4)},
	}, res)

	itr, err = ddb.GetStates(context.Background(), ns, "k1", "k5")
	require.NoError(t, err)
	res, err = iterators.ReadAllValues(itr)
	require.NoError(t, err)
	expected := vp.RemoveNils([]driver.VaultRead{
		{Key: "k1", Raw: []byte("k1_value"), Version: versionBlockTxNumToBytes(35, 3)},
	})
	require.Equal(t, expected, res)
}

func TTestShardLikeCommit(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	k1 := "key1"
	k2 := "key2"

	// Populate the DB with some data at some height
	err := ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k1: {Raw: []byte("k1val"), Version: versionBlockTxNumToBytes(35, 1)},
			k2: {Raw: []byte("k2val"), Version: versionBlockTxNumToBytes(37, 3)},
		},
	}})
	require.NoError(t, err)

	aVault, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)

	// SCENARIO 1: there is a read conflict in the proposed rwset
	// create the read-write set
	rwsb := &driver.ReadWriteSet{
		Reads:         map[driver.Namespace]driver.NamespaceReads{},
		OrderedReads:  map[string][]string{},
		Writes:        map[string]driver.NamespaceWrites{},
		OrderedWrites: map[string][]string{},
		MetaWrites:    map[string]driver.KeyedMetaWrites{},
	}
	rwsb.ReadSet.Add(ns, k1, versionBlockTxNumToBytes(35, 1))
	rwsb.ReadSet.Add(ns, k2, versionBlockTxNumToBytes(37, 2))
	require.NoError(t, rwsb.WriteSet.Add(ns, k1, []byte("k1FromTxidInvalid")))
	require.NoError(t, rwsb.WriteSet.Add(ns, k2, []byte("k2FromTxidInvalid")))
	marshaller := vp.NewMarshaller()
	rwsBytes, err := marshaller.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	// give it to the kvs and check whether it's valid - it won't be
	rwset, err := aVault.NewRWSetFromBytes(context.Background(), "txid-invalid", rwsBytes)
	require.NoError(t, err)
	err = rwset.IsValid(t.Context())
	require.EqualError(t, err, "invalid read [namespace:key2]: vault at version [[0 0 0 37 0 0 0 3]], read-write set at version [[0 0 0 37 0 0 0 2]]")

	// close the read-write set, even in case of error
	rwset.Done()

	// check the status, it should be busy
	code, _, err := aVault.Status(context.Background(), "txid-invalid")
	require.NoError(t, err)
	require.Equal(t, busy, code)

	// now in case of error we won't commit the read-write set, so we should discard it
	err = aVault.DiscardTx(context.Background(), "txid-invalid", "")
	require.NoError(t, err)

	// check the status, it should be invalid
	code, _, err = aVault.Status(context.Background(), "txid-invalid")
	require.NoError(t, err)
	require.Equal(t, invalid, code)

	// SCENARIO 2: there is no read conflict
	// create the read-write set
	rwsb = &driver.ReadWriteSet{
		Reads:         map[driver.Namespace]driver.NamespaceReads{},
		OrderedReads:  map[string][]string{},
		Writes:        map[string]driver.NamespaceWrites{},
		OrderedWrites: map[string][]string{},
		MetaWrites:    map[string]driver.KeyedMetaWrites{},
	}
	rwsb.ReadSet.Add(ns, k1, versionBlockTxNumToBytes(35, 1))
	rwsb.ReadSet.Add(ns, k2, versionBlockTxNumToBytes(37, 3))
	require.NoError(t, rwsb.WriteSet.Add(ns, k1, []byte("k1FromTxidValid")))
	require.NoError(t, rwsb.WriteSet.Add(ns, k2, []byte("k2FromTxidValid")))
	rwsBytes, err = marshaller.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	// give it to the kvs and check whether it's valid - it will be
	rwset, err = aVault.NewRWSetFromBytes(context.Background(), "txid-valid", rwsBytes)
	require.NoError(t, err)
	err = rwset.IsValid(t.Context())
	require.NoError(t, err)

	// close the read-write set
	rwset.Done()

	// presumably the cross-shard protocol continues...

	// check the status, it should be busy
	code, _, err = aVault.Status(context.Background(), "txid-valid")
	require.NoError(t, err)
	require.Equal(t, busy, code)

	// we're now asked to really commit
	err = aVault.CommitTX(context.TODO(), "txid-valid", 38, 10)
	require.NoError(t, err)

	// check the status, it should be valid
	code, _, err = aVault.Status(context.Background(), "txid-valid")
	require.NoError(t, err)
	require.Equal(t, valid, code)

	// check the content of the kvs after that
	vv, err := ddb.GetState(context.Background(), ns, k1)
	require.NoError(t, err)
	require.Equal(t, &driver.VaultRead{Key: "key1", Raw: []byte("k1FromTxidValid"), Version: versionBlockTxNumToBytes(38, 10)}, vv)

	vv, err = ddb.GetState(context.Background(), ns, k2)
	require.NoError(t, err)
	require.Equal(t, &driver.VaultRead{Key: "key2", Raw: []byte("k2FromTxidValid"), Version: versionBlockTxNumToBytes(38, 10)}, vv)

	// all interceptors should be gone
	require.Empty(t, aVault.interceptors)
}

func TTestVaultErr(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	vault1, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	err = vault1.CommitTX(context.TODO(), "non-existent", 0, 0)
	require.ErrorContains(t, err, "read-write set for txids [[non-existent]] could not be found")
	err = vault1.DiscardTx(context.Background(), "non-existent", "")
	require.EqualError(t, err, "read-write set for txids [[non-existent]] could not be found")

	rws := &driver.ReadWriteSet{
		Reads:        map[driver.Namespace]driver.NamespaceReads{},
		OrderedReads: map[string][]string{},
	}
	rws.ReadSet.Add("pineapple", "key", versionBlockTxNumToBytes(35, 1))
	m := vp.NewMarshaller()
	rwsBytes, err := m.Marshal("pineapple", rws)
	require.NoError(t, err)

	ncrwset, err := vault1.NewRWSet(context.Background(), "not-closed")
	require.NoError(t, err)
	_, err = vault1.NewRWSet(context.Background(), "not-closed")
	require.ErrorIs(t, err, ErrRWSetOpen)
	_, err = vault1.NewRWSetFromBytes(context.Background(), "not-closed", rwsBytes)
	require.ErrorIs(t, err, ErrRWSetOpen)
	err = vault1.Match(context.Background(), "not-closed", rwsBytes)
	require.ErrorIs(t, err, ErrRWSetOpen)
	err = vault1.CommitTX(context.TODO(), "not-closed", 0, 0)
	require.ErrorIs(t, err, ErrRWSetOpen)
	err = vault1.DiscardTx(context.Background(), "not-closed", "")
	require.ErrorIs(t, err, ErrRWSetOpen)

	// as a sanity-check we close it now and will be able to discard it
	ncrwset.Done()
	err = vault1.DiscardTx(context.Background(), "not-closed", "pineapple")
	require.NoError(t, err)
	vc, message, err := vault1.Status(context.Background(), "not-closed")
	require.NoError(t, err)
	require.Equal(t, "pineapple", message)
	require.Equal(t, invalid, vc)

	_, err = vault1.NewRWSetFromBytes(context.Background(), "bogus", []byte("barf"))
	require.Contains(t, err.Error(), "provided invalid read-write set bytes")

	code, _, err := vault1.Status(context.Background(), "unknown-txid")
	require.NoError(t, err)
	require.Equal(t, unknown, code)
}

// TTestKeyEncoding checks that the store keeps distinct keys distinct and
// orders them bytewise, as Fabric does: a composite key and a plain key that
// spells out a textual escape of it are separate states, a key that looks like a
// Postgres bytea literal is stored verbatim, and a partial-composite-key range
// scan returns every child whatever its next character.
func TTestKeyEncoding(t *testing.T, ddb driver.VaultStore, _ artifactsProvider) {
	t.Helper()
	ctx := t.Context()
	const ns = "ns"
	composite := compose.CreateCompositeKeyOrPanic(&strings.Builder{}, "Token", "alice")
	childLetter := compose.CreateCompositeKeyOrPanic(&strings.Builder{}, "Token", "alice", "xyz")
	childDigit := compose.CreateCompositeKeyOrPanic(&strings.Builder{}, "Token", "alice", "123")
	sibling := compose.CreateCompositeKeyOrPanic(&strings.Builder{}, "Token", "bob")
	keys := []driver.PKey{composite, childLetter, childDigit, sibling, "?0?Token?0?alice?0?", `\x41`}

	writes := driver.VaultWrites{ns: {}}
	metaWrites := driver.VaultMetaWrites{ns: {}}
	for _, k := range keys {
		writes[ns][k] = driver.VaultValue{Raw: []byte(k), Version: []byte("v")}
		metaWrites[ns][k] = driver.VaultMetadataValue{Metadata: map[string][]byte{"k": []byte(k)}, Version: []byte("v")}
	}
	require.NoError(t, ddb.Store(ctx, driver.TxWrites{Writes: writes, MetaWrites: metaWrites}))

	for _, k := range keys {
		read, err := ddb.GetState(ctx, ns, k)
		require.NoError(t, err)
		require.NotNil(t, read, "key [%q]", k)
		require.Equal(t, k, read.Key)
		require.Equal(t, []byte(k), read.Raw)

		meta, _, err := ddb.GetStateMetadata(ctx, ns, k)
		require.NoError(t, err)
		require.Equal(t, []byte(k), meta["k"], "key [%q]", k)
	}

	start, end, err := compose.CreateRangeKeysForPartialCompositeKey("Token", "alice")
	require.NoError(t, err)
	it, err := ddb.GetStateRange(ctx, ns, start, end)
	require.NoError(t, err)
	reads, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	got := make([]driver.PKey, len(reads))
	for i, r := range reads {
		got[i] = r.Key
	}
	require.Equal(t, []driver.PKey{composite, childDigit, childLetter}, got)
}

// TTestLateReplicaCommit checks that two replicas sharing one store, each with
// its own cache, keep a key's latest value when one of them commits a block
// late: replica A holds tx X as Busy, replica B commits X in block 10 and then
// Y in block 11, both writing the same key, and A then commits X. The key must
// hold Y's value and version.
func TTestLateReplicaCommit(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	ctx := t.Context()

	// Two replicas on one store, each with its own cache.
	va, err := vp.NewCachedVault(ddb)
	require.NoError(t, err)
	vb, err := vp.NewCachedVault(ddb)
	require.NoError(t, err)

	// Replica A endorses X, which leaves X Busy.
	rws, err := va.NewRWSet(ctx, "X")
	require.NoError(t, err)

	err = rws.SetState(ctx, ns, "K", []byte("vX"))
	require.NoError(t, err)
	rws.Done()

	valCode, _, err := va.Status(ctx, "X")
	require.NoError(t, err)
	require.Equal(t, busy, valCode)

	// Replica B commits X in block 10 and Y in block 11, both writing K.
	rws, err = vb.NewRWSet(ctx, "X")
	require.NoError(t, err)
	err = rws.SetState(ctx, ns, "K", []byte("vX"))
	require.NoError(t, err)
	rws.Done()

	err = vb.CommitTX(ctx, "X", 10, 0)
	require.NoError(t, err)

	rws, err = vb.NewRWSet(ctx, "Y")
	require.NoError(t, err)
	err = rws.SetState(ctx, ns, "K", []byte("vY"))
	require.NoError(t, err)
	rws.Done()

	err = vb.CommitTX(ctx, "Y", 11, 0)
	require.NoError(t, err)

	// Replica A reaches block 10 late and commits X again, which releases its
	// read-write set.
	err = va.CommitTX(ctx, "X", 10, 0)
	require.NoError(t, err)
	require.False(t, va.RWSExists(ctx, "X"))

	// K must keep Y's value and version.
	vaultRead, err := ddb.GetState(ctx, ns, "K")
	require.NoError(t, err)

	require.Equal(t, []byte("vY"), vaultRead.Raw)
	require.Equal(t, versionBlockTxNumToBytes(11, 0), vaultRead.Version)
}

// TTestStoreSkipsValidTx stores a batch that holds a transaction already Valid
// together with a new one. The Valid one must not overwrite the key a later
// transaction wrote, and the new one must still be written.
func TTestStoreSkipsValidTx(t *testing.T, ddb driver.VaultStore, _ artifactsProvider) {
	t.Helper()
	ns := "namespace"
	ctx := t.Context()

	x := driver.TxWrites{
		TxID:   "X",
		Writes: driver.VaultWrites{ns: {"K": {Raw: []byte("vX"), Version: versionBlockTxNumToBytes(10, 0)}}},
		MetaWrites: driver.VaultMetaWrites{ns: {"K": {
			Metadata: map[string][]byte{"owner": []byte("x")},
			Version:  versionBlockTxNumToBytes(10, 0),
		}}},
	}
	y := driver.TxWrites{
		TxID:   "Y",
		Writes: driver.VaultWrites{ns: {"K": {Raw: []byte("vY"), Version: versionBlockTxNumToBytes(11, 0)}}},
		MetaWrites: driver.VaultMetaWrites{ns: {"K": {
			Metadata: map[string][]byte{"owner": []byte("y")},
			Version:  versionBlockTxNumToBytes(11, 0),
		}}},
	}
	z := driver.TxWrites{
		TxID:   "Z",
		Writes: driver.VaultWrites{ns: {"K2": {Raw: []byte("vZ"), Version: versionBlockTxNumToBytes(12, 0)}}},
	}
	require.NoError(t, ddb.Store(ctx, x))
	require.NoError(t, ddb.Store(ctx, y))

	require.NoError(t, ddb.Store(ctx, x, z))

	k, err := ddb.GetState(ctx, ns, "K")
	require.NoError(t, err)
	require.Equal(t, []byte("vY"), k.Raw)
	require.Equal(t, versionBlockTxNumToBytes(11, 0), k.Version)

	meta, _, err := ddb.GetStateMetadata(ctx, ns, "K")
	require.NoError(t, err)
	require.Equal(t, []byte("y"), meta["owner"])

	k2, err := ddb.GetState(ctx, ns, "K2")
	require.NoError(t, err)
	require.Equal(t, []byte("vZ"), k2.Raw)

	for _, txID := range []driver.TxID{"X", "Y", "Z"} {
		status, err := ddb.GetTxStatus(ctx, txID)
		require.NoError(t, err)
		require.Equal(t, driver.TxStatusValid, status.Code, txID)
	}
}

func TTestMerge(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	k1 := "key1"
	k2 := "key2"
	k3 := "key3"
	txid := "txid"
	ne1Key := "notexist1"
	ne2Key := "notexist2"

	// create DB and kvs
	vault2, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	err = ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k1: {Raw: []byte("v1"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}})
	require.NoError(t, err)

	rws, err := vault2.NewRWSet(context.Background(), txid)
	require.NoError(t, err)
	defer rws.Done()
	v, err := rws.GetState(t.Context(), ns, k1)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)
	v, err = rws.GetState(t.Context(), ns, ne1Key)
	require.NoError(t, err)
	require.Equal(t, []byte(nil), v)
	err = rws.SetState(t.Context(), ns, k2, []byte("v2"))
	require.NoError(t, err)
	err = rws.SetStateMetadata(t.Context(), ns, k3, map[string][]byte{"k3": []byte("v3")})
	require.NoError(t, err)

	rwsb := &driver.ReadWriteSet{
		Reads:         map[driver.Namespace]driver.NamespaceReads{},
		OrderedReads:  map[string][]string{},
		Writes:        map[string]driver.NamespaceWrites{},
		OrderedWrites: map[string][]string{},
		MetaWrites:    map[string]driver.KeyedMetaWrites{},
	}
	rwsb.ReadSet.Add(ns, k1, versionBlockTxNumToBytes(35, 1))
	rwsb.ReadSet.Add(ns, ne2Key, nil)
	require.NoError(t, rwsb.WriteSet.Add(ns, k1, []byte("newv1")))
	require.NoError(t, rwsb.MetaWriteSet.Add(ns, k1, map[string][]byte{"k1": []byte("v1")}))
	m := vp.NewMarshaller()
	rwsBytes, err := m.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	rw := rws.(*Interceptor).RWs()
	err = rws.AppendRWSet(rwsBytes)
	require.NoError(t, err)
	require.Equal(t, driver.NamespaceKeyedMetaWrites{
		"namespace": {
			"key1": {"k1": []byte("v1")},
			"key3": {"k3": []byte("v3")},
		},
	}, rw.MetaWrites)
	require.Equal(t, driver.Writes{"namespace": {
		"key1": []byte("newv1"),
		"key2": []byte("v2"),
	}}, rw.Writes)
	require.Equal(t, driver.Reads{
		"namespace": {
			"key1":      versionBlockTxNumToBytes(35, 1),
			"notexist1": nil,
			"notexist2": nil,
		},
	}, rw.Reads)

	rwsb = &driver.ReadWriteSet{
		Reads:        map[driver.Namespace]driver.NamespaceReads{},
		OrderedReads: map[string][]string{},
	}
	rwsb.ReadSet.Add(ns, k1, versionBlockTxNumToBytes(36, 1))
	rwsBytes, err = m.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	err = rws.AppendRWSet(rwsBytes)
	require.EqualError(t, err, "invalid read [namespace:key1]: previous value returned at version [[0 0 0 36 0 0 0 1]], current value at version [[0 0 0 35 0 0 0 1]]")

	rwsb = &driver.ReadWriteSet{
		Writes:        map[string]driver.NamespaceWrites{},
		OrderedWrites: map[string][]string{},
	}
	require.NoError(t, rwsb.WriteSet.Add(ns, k2, []byte("v2")))
	rwsBytes, err = m.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	err = rws.AppendRWSet(rwsBytes)
	require.EqualError(t, err, "duplicate write entry for key namespace:key2")

	err = rws.AppendRWSet([]byte("barf"))
	require.Contains(t, err.Error(), "provided invalid read-write set bytes")

	txRWSet := &rwset.TxReadWriteSet{
		NsRwset: []*rwset.NsReadWriteSet{
			{Rwset: []byte("barf")},
		},
	}
	rwsBytes, err = proto.Marshal(txRWSet)
	require.NoError(t, err)

	err = rws.AppendRWSet(rwsBytes)
	require.Contains(t, err.Error(), "provided invalid read-write set bytes")

	rwsb = &driver.ReadWriteSet{
		MetaWrites: map[string]driver.KeyedMetaWrites{},
	}
	require.NoError(t, rwsb.MetaWriteSet.Add(ns, k3, map[string][]byte{"k": []byte("v")}))
	rwsBytes, err = m.Marshal("pineapple", rwsb)
	require.NoError(t, err)

	err = rws.AppendRWSet(rwsBytes)
	require.EqualError(t, err, "duplicate metadata write entry for key namespace:key3")
}

func TTestInspector(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	txid := "txid"
	ns := "ns"
	k1 := "\x00k1"
	k2 := "k2"

	// create DB and kvs
	aVault, err := vp.NewNonCachedVault(ddb)
	require.NoError(t, err)
	err = ddb.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k1: {Raw: []byte("v1"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}})
	require.NoError(t, err)

	rws, err := aVault.NewRWSet(context.Background(), txid)
	require.NoError(t, err)
	v, err := rws.GetState(t.Context(), ns, k1)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)
	err = rws.SetState(t.Context(), ns, k2, []byte("v2"))
	require.NoError(t, err)
	rws.Done()

	b, err := rws.Bytes()
	require.NoError(t, err)

	i, err := aVault.InspectRWSet(context.Background(), b)
	require.NoError(t, err)
	require.NoError(t, i.IsValid(t.Context()))

	// the ephemeral rwset can "see" its own writes
	v, err = i.GetState(t.Context(), ns, k2)
	require.NoError(t, err)
	require.Equal(t, []byte("v2"), v)

	k, v, err := i.GetWriteAt(ns, 0)
	require.NoError(t, err)
	require.Equal(t, k2, k)
	require.Equal(t, []byte("v2"), v)

	k, v, err = i.GetReadAt(t.Context(), ns, 0)
	require.NoError(t, err)
	require.Equal(t, k1, k)
	require.Equal(t, []byte(nil), v)

	require.Equal(t, 1, i.NumReads(ns))
	require.Equal(t, 1, i.NumWrites(ns))
	require.Equal(t, []string{"ns"}, i.Namespaces())

	i.Done()

	// check filtering
	i, err = aVault.InspectRWSet(context.Background(), b, "pineapple")
	require.NoError(t, err)
	require.NoError(t, i.IsValid(t.Context()))
	require.Empty(t, i.Namespaces())
	i.Done()

	i, err = aVault.InspectRWSet(context.Background(), b, ns)
	require.NoError(t, err)
	require.NoError(t, i.IsValid(t.Context()))
	require.Equal(t, []string{ns}, i.Namespaces())
	i.Done()
}

func TTestRun(t *testing.T, db1, db2 driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ns := "namespace"
	k1 := "key1"
	k1Meta := "key1Meta"
	k2 := "key2"
	txid := "txid1"

	// create and populate 2 DBs
	err := db1.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k1: {Raw: []byte("v1"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}, MetaWrites: driver.VaultMetaWrites{
		ns: map[driver.PKey]driver.VaultMetadataValue{
			k1Meta: {Metadata: map[string][]byte{"metakey": []byte("metavalue")}},
		},
	}})
	require.NoError(t, err)

	err = db2.Store(context.Background(), driver.TxWrites{Writes: driver.VaultWrites{
		ns: map[driver.PKey]driver.VaultValue{
			k1: {Raw: []byte("v1"), Version: versionBlockTxNumToBytes(35, 1)},
		},
	}, MetaWrites: driver.VaultMetaWrites{
		ns: map[driver.PKey]driver.VaultMetadataValue{
			k1Meta: {Metadata: map[string][]byte{"metakey": []byte("metavalue")}},
		},
	}})
	require.NoError(t, err)

	compare(t, ns, db1, db2)

	// create 2 vaults
	vault1, err := vp.NewNonCachedVault(db1)
	require.NoError(t, err)
	vault2, err := vp.NewNonCachedVault(db2)
	require.NoError(t, err)

	rws, err := vault1.NewRWSet(context.Background(), txid)
	require.NoError(t, err)

	rws2, err := vault2.NewRWSet(context.Background(), txid) // here 1
	require.NoError(t, err)
	rws2.Done()

	// GET K1
	v, err := rws.GetState(t.Context(), ns, k1, driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k1 /* , fabric.FromStorage */)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	// GET K1Meta
	vMap, err := rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta /* , fabric.FromStorage */)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"metakey": []byte("metavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"metakey": []byte("metavalue")}, vMap)

	// SET K1
	err = rws.SetState(t.Context(), ns, k1, []byte("v1_updated"))
	require.NoError(t, err)

	// GET K1 after setting it
	v, err = rws.GetState(t.Context(), ns, k1, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte("v1_updated"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromStorage)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v1_updated"), v)

	// SET K1
	err = rws.SetStateMetadata(t.Context(), ns, k1Meta, map[string][]byte{"newmetakey": []byte("newmetavalue")})
	require.NoError(t, err)

	// GET K1Meta after setting it
	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta /* , fabric.FromStorage */)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"metakey": []byte("metavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	// GET K2
	v, err = rws.GetState(t.Context(), ns, k2, driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromStorage)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromBoth)
	require.NoError(t, err)
	require.Nil(t, v)

	// SET K2
	err = rws.SetState(t.Context(), ns, k2, []byte("v2_updated"))
	require.NoError(t, err)

	// GET K2 after setting it
	v, err = rws.GetState(t.Context(), ns, k2, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromStorage)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	// we're done with this read-write set, we serialise it
	rws.Done()
	rwsBytes, err := rws.Bytes()
	require.NoError(t, err)
	require.NotNil(t, rwsBytes)

	require.NoError(t, vault1.Match(context.Background(), txid, rwsBytes))
	require.Error(t, vault1.Match(context.Background(), txid, []byte("pineapple")))

	// we open the read-write set fabric.From the other kvs
	rws, err = vault2.NewRWSetFromBytes(context.Background(), txid, rwsBytes)
	require.NoError(t, err)

	require.Equal(t, []string{ns}, rws.Namespaces())
	// we check reads positionally
	nReads := rws.NumReads(ns)
	require.Equal(t, 3, nReads)
	rKey, rKeyVal, err := rws.GetReadAt(t.Context(), ns, 0)
	require.NoError(t, err)
	require.Equal(t, k1, rKey)
	require.Equal(t, []byte("v1"), rKeyVal)
	rKey, rKeyVal, err = rws.GetReadAt(t.Context(), ns, 1)
	require.NoError(t, err)
	require.Equal(t, k1Meta, rKey)
	require.Empty(t, rKeyVal)
	rKey, rKeyVal, err = rws.GetReadAt(t.Context(), ns, 2)
	require.NoError(t, err)
	require.Equal(t, k2, rKey)
	require.Equal(t, []byte(nil), rKeyVal)
	_, _, err = rws.GetReadAt(t.Context(), ns, 3)
	require.EqualError(t, err, "no read at position 3 for namespace namespace")
	nReads = rws.NumReads("barf")
	require.Equal(t, 0, nReads)
	// we check writes positionally
	nWrites := rws.NumWrites(ns)
	require.Equal(t, 2, nWrites)
	nWrites = rws.NumWrites("barfobarfs")
	require.Equal(t, 0, nWrites)
	wKey, wKeyVal, err := rws.GetWriteAt(ns, 0)
	require.NoError(t, err)
	require.Equal(t, k1, wKey)
	require.Equal(t, []byte("v1_updated"), wKeyVal)
	wKey, wKeyVal, err = rws.GetWriteAt(ns, 1)
	require.NoError(t, err)
	require.Equal(t, k2, wKey)
	require.Equal(t, []byte("v2_updated"), wKeyVal)
	_, _, err = rws.GetWriteAt(ns, 2)
	require.EqualError(t, err, "no write at position 2 for namespace namespace")

	// GET K1
	v, err = rws.GetState(t.Context(), ns, k1, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte("v1_updated"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromStorage)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v1_updated"), v)

	// GET K2
	v, err = rws.GetState(t.Context(), ns, k2, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromStorage)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	// GET K1Meta
	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta /* , fabric.FromStorage */)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"metakey": []byte("metavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	// DELETE K1
	err = rws.DeleteState(t.Context(), ns, k1)
	require.NoError(t, err)

	// GET K1
	v, err = rws.GetState(t.Context(), ns, k1, driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromStorage)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromBoth)
	require.NoError(t, err)
	require.Nil(t, v)

	// we're done with this read-write set, we serialise it
	rws.Done()
	rwsBytes, err = rws.Bytes()
	require.NoError(t, err)
	require.NotNil(t, rwsBytes)

	// we open the read-write set fabric.From the first kvs again
	rws, err = vault1.NewRWSetFromBytes(context.Background(), txid, rwsBytes)
	require.NoError(t, err)

	require.Equal(t, []string{ns}, rws.Namespaces())
	// we check reads positionally
	nReads = rws.NumReads(ns)
	require.Equal(t, 3, nReads)
	rKey, rKeyVal, err = rws.GetReadAt(t.Context(), ns, 0)
	require.NoError(t, err)
	require.Equal(t, k1, rKey)
	require.Equal(t, []byte("v1"), rKeyVal)
	rKey, rKeyVal, err = rws.GetReadAt(t.Context(), ns, 1)
	require.NoError(t, err)
	require.Equal(t, k1Meta, rKey)
	require.Empty(t, rKeyVal)
	rKey, rKeyVal, err = rws.GetReadAt(t.Context(), ns, 2)
	require.NoError(t, err)
	require.Equal(t, k2, rKey)
	require.Equal(t, []byte(nil), rKeyVal)
	_, _, err = rws.GetReadAt(t.Context(), ns, 3)
	require.EqualError(t, err, "no read at position 3 for namespace namespace")
	nReads = rws.NumReads("barf")
	require.Equal(t, 0, nReads)
	// we check writes positionally
	nWrites = rws.NumWrites(ns)
	require.Equal(t, 2, nWrites)
	nWrites = rws.NumWrites("barfobarfs")
	require.Equal(t, 0, nWrites)
	wKey, wKeyVal, err = rws.GetWriteAt(ns, 0)
	require.NoError(t, err)
	require.Equal(t, k1, wKey)
	require.Equal(t, []byte(nil), wKeyVal)
	wKey, wKeyVal, err = rws.GetWriteAt(ns, 1)
	require.NoError(t, err)
	require.Equal(t, k2, wKey)
	require.Equal(t, []byte("v2_updated"), wKeyVal)
	_, _, err = rws.GetWriteAt(ns, 2)
	require.EqualError(t, err, "no write at position 2 for namespace namespace")

	// GET K2
	v, err = rws.GetState(t.Context(), ns, k2, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromStorage)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k2, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, []byte("v2_updated"), v)

	// GET K1
	v, err = rws.GetState(t.Context(), ns, k1, driver.FromIntermediate)
	require.NoError(t, err)
	require.Nil(t, v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromStorage)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), v)

	v, err = rws.GetState(t.Context(), ns, k1, driver.FromBoth)
	require.NoError(t, err)
	require.Nil(t, v)

	// GET K1Meta
	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromIntermediate)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta /* , fabric.FromStorage */)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"metakey": []byte("metavalue")}, vMap)

	vMap, err = rws.GetStateMetadata(t.Context(), ns, k1Meta, driver.FromBoth)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, vMap)

	// we're done with this read-write set
	rws.Done()

	compare(t, ns, db1, db2)

	// we expect a busy txid in the Store
	code, _, err := vault1.Status(context.Background(), txid)
	require.NoError(t, err)
	require.Equal(t, busy, code)
	code, _, err = vault2.Status(context.Background(), txid)
	require.NoError(t, err)
	require.Equal(t, busy, code)

	compare(t, ns, db1, db2)

	// we commit it in both
	err = vault1.CommitTX(context.TODO(), txid, 35, 2)
	require.NoError(t, err)
	err = vault2.CommitTX(context.TODO(), txid, 35, 2)
	require.NoError(t, err)

	// all interceptors should be gone
	require.Empty(t, vault1.interceptors)
	require.Empty(t, vault2.interceptors)

	compare(t, ns, db1, db2)
	// we expect a valid txid in the Store
	code, _, err = vault1.Status(context.Background(), txid)
	require.NoError(t, err)
	require.Equal(t, valid, code)
	code, _, err = vault2.Status(context.Background(), txid)
	require.NoError(t, err)
	require.Equal(t, valid, code)

	compare(t, ns, db1, db2)

	vv1, err := db1.GetState(context.Background(), ns, k1)
	require.NoError(t, err)
	require.Nil(t, vv1.Raw)
	require.Zero(t, vv1.Version)

	vv2, err := db2.GetState(context.Background(), ns, k1)
	require.NoError(t, err)
	require.Equal(t, vv1, vv2)

	vv1, err = db1.GetState(context.Background(), ns, k2)
	require.NoError(t, err)
	vv2, err = db2.GetState(context.Background(), ns, k2)
	require.NoError(t, err)
	require.Equal(t, &driver.VaultRead{Key: "key2", Raw: []byte("v2_updated"), Version: versionBlockTxNumToBytes(35, 2)}, vv1)
	require.Equal(t, vv1, vv2)

	meta1, ver1, err := db1.GetStateMetadata(context.Background(), ns, k1Meta)
	require.NoError(t, err)
	versionMarshaller := BlockTxIndexVersionMarshaller{}
	b1, t1, err := versionMarshaller.FromBytes(ver1)
	require.NoError(t, err)
	meta2, ver2, err := db2.GetStateMetadata(context.Background(), ns, k1Meta)
	require.NoError(t, err)
	b2, t2, err := versionMarshaller.FromBytes(ver2)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"newmetakey": []byte("newmetavalue")}, meta1)
	require.Equal(t, uint64(35), b1)
	require.Equal(t, uint64(2), t1)
	require.Equal(t, meta1, meta2)
	require.Equal(t, b1, b2)
	require.Equal(t, t1, t2)
}

func compare(t *testing.T, ns string, db1, db2 driver.VaultStore) {
	t.Helper()
	// we expect the underlying databases to be identical
	itr, err := db1.GetAllStates(context.Background(), ns)
	require.NoError(t, err)
	res1, err := iterators.ReadAllValues(itr)
	require.NoError(t, err)
	slices.SortFunc(res1, byKey) //nolint:govet

	itr, err = db2.GetAllStates(context.Background(), ns)
	require.NoError(t, err)
	res2, err := iterators.ReadAllValues(itr)
	require.NoError(t, err)
	slices.SortFunc(res2, byKey) //nolint:govet

	require.Equal(t, res1, res2)
}

func byKey(a, b driver.VaultRead) int { return strings.Compare(a.Key, b.Key) }

func versionBlockTxNumToBytes(block driver.BlockNum, txNum driver.TxNum) []byte {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint32(buf[:4], uint32(block))
	binary.BigEndian.PutUint32(buf[4:], uint32(txNum))
	return buf
}

// TTestLateRWSetKeepsValid checks that a read-write set opened for a transaction that is
// already Valid leaves it Valid in the store, writes included. A Fabric endorser
// that processes a namespace relies on it: its committer may commit a transaction from its
// block before a late responder opens a read-write set for it, and the responder must not
// turn it back to Busy, which no block would commit again.
func TTestLateRWSetKeepsValid(t *testing.T, ddb driver.VaultStore, vp artifactsProvider) {
	t.Helper()
	ctx := context.Background()
	vault, err := vp.NewCachedVault(ddb)
	require.NoError(t, err)

	// The committer commits the transaction from its block.
	rws, err := vault.NewRWSet(ctx, "late")
	require.NoError(t, err)
	require.NoError(t, rws.SetState(ctx, "ns", "key", []byte("committed")))
	rws.Done()
	require.NoError(t, vault.CommitTX(ctx, "late", 1, 0))

	// A late responder opens a read-write set for it and fails without storing anything.
	rws, err = vault.NewRWSet(ctx, "late")
	require.NoError(t, err)
	rws.Done()

	// Read the store: the cached vault would answer Valid from its cache.
	status, err := ddb.GetTxStatus(ctx, "late")
	require.NoError(t, err)
	require.Equal(t, driver.TxStatusValid, status.Code, "the store keeps it Valid")
	qe, err := vault.NewQueryExecutor(ctx)
	require.NoError(t, err)
	read, err := qe.GetState(ctx, "ns", "key")
	require.NoError(t, err)
	require.NoError(t, qe.Done())
	require.Equal(t, []byte("committed"), read.Raw, "its writes stay committed")
}
