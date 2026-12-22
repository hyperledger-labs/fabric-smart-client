/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// newTestInspector returns an Inspector over an empty read-write set.
func newTestInspector() *Inspector {
	return &Inspector{Rws: rwset.EmptyRWSet()}
}

// TestInspectorReadOnly checks that every write, and a direct ledger read, fails.
func TestInspectorReadOnly(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	ctx := t.Context()
	require.Error(t, i.SetState(ctx, "ns", "key", []byte("v")))
	require.Error(t, i.AddReadAt(ctx, "ns", "key", nil))
	require.Error(t, i.DeleteState(ctx, "ns", "key"))
	require.Error(t, i.SetStateMetadata(ctx, "ns", "key", nil))
	require.Error(t, i.SetStateMetadatas(ctx, "ns", map[string]fstore.VaultMetadataValue{"key": {}})["key"])
	_, err := i.GetDirectState(ctx, "ns", "key")
	require.Error(t, err)
}

// TestInspectorLifecycle covers the two lifecycle methods, which are fixed
// answers: the inspector is never closed and Done is a no-op.
func TestInspectorLifecycle(t *testing.T) {
	t.Parallel()

	i := newTestInspector()

	require.False(t, i.IsClosed())

	i.Done()
	require.False(t, i.IsClosed(), "Done must not close the inspector")
}

// TestInspectorGetStateMetadata checks metadata reads resolve against the
// underlying MetaWriteSet, and that a miss returns nil rather than erroring.
func TestInspectorGetStateMetadata(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	meta := map[string][]byte{"key": []byte("value")}
	require.NoError(t, i.Rws.MetaWriteSet.Add("ns", "k1", meta))

	got, err := i.GetStateMetadata(t.Context(), "ns", "k1")
	require.NoError(t, err)
	require.Equal(t, meta, got)

	missing, err := i.GetStateMetadata(t.Context(), "ns", "absent")
	require.NoError(t, err)
	require.Nil(t, missing)

	missingNs, err := i.GetStateMetadata(t.Context(), "other", "k1")
	require.NoError(t, err)
	require.Nil(t, missingNs)
}

// TestInspectorGetReadKeyAt covers both branches: a position within the
// ordered read set, and one past its end.
func TestInspectorGetReadKeyAt(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	i.Rws.ReadSet.Add("ns", "k1", nil)
	i.Rws.ReadSet.Add("ns", "k2", nil)

	key, err := i.GetReadKeyAt("ns", 0)
	require.NoError(t, err)
	require.Equal(t, vstore.PKey("k1"), key)

	key, err = i.GetReadKeyAt("ns", 1)
	require.NoError(t, err)
	require.Equal(t, vstore.PKey("k2"), key)

	_, err = i.GetReadKeyAt("ns", 2)
	require.ErrorContains(t, err, "no read at position 2 for namespace ns")

	_, err = i.GetReadKeyAt("ns", -1)
	require.ErrorContains(t, err, "no read at position -1 for namespace ns")

	_, err = i.GetReadKeyAt("absent", 0)
	require.ErrorContains(t, err, "no read at position 0 for namespace absent")
}

func TestInspectorGetReadVersion(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	i.Rws.ReadSet.Add("ns", "k1", []byte("v1"))

	version, err := i.GetReadVersion("ns", "k1")
	require.NoError(t, err)
	require.Equal(t, driver.RawVersion("v1"), version)

	_, err = i.GetReadVersion("ns", "k2")
	require.ErrorContains(t, err, "no read of key k2 for namespace ns")
}

// TestInspectorGetReadAt checks that an inspected rwset does not serve a read
// from its write set.
func TestInspectorGetReadAt(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	i.Rws.ReadSet.Add("ns", "k1", nil)
	require.NoError(t, i.Rws.WriteSet.Add("ns", "k1", []byte("v1")))

	// The write set holds k1, but an inspected rwset cannot load the read of it.
	_, _, err := i.GetReadAt(t.Context(), "ns", 0)
	require.ErrorContains(t, err, "an inspected rwset has no ledger")
}

// TestInspectorGetWriteAt covers the out-of-range branch alongside the hit.
func TestInspectorGetWriteAt(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	require.NoError(t, i.Rws.WriteSet.Add("ns", "k1", []byte("v1")))

	key, val, err := i.GetWriteAt("ns", 0)
	require.NoError(t, err)
	require.Equal(t, vstore.PKey("k1"), key)
	require.Equal(t, vstore.RawValue("v1"), val)

	_, _, err = i.GetWriteAt("ns", 1)
	require.ErrorContains(t, err, "no write at position 1 for namespace ns")
}

// TestInspectorBytesAndEquals checks that Bytes returns an error, having no
// transaction ID to serialize with, and that Equals compares the read-write sets.
func TestInspectorBytesAndEquals(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	require.NoError(t, i.Rws.WriteSet.Add("ns", "k1", []byte("v1")))
	_, err := i.Bytes()
	require.Error(t, err)

	same := newTestInspector()
	require.NoError(t, same.Rws.WriteSet.Add("ns", "k1", []byte("v1")))
	require.NoError(t, i.Equals(same))
	require.NoError(t, i.Equals(newTestInspector(), "other"))
	require.ErrorContains(t, i.Equals(newTestInspector()), "writes do not match")
	require.ErrorContains(t, i.Equals(nil), "cannot compare")
}

// TestInspectorGetStateOptions checks that GetState and GetStateMetadata reject
// more than one option and an unknown one.
func TestInspectorGetStateOptions(t *testing.T) {
	t.Parallel()

	i := newTestInspector()
	_, err := i.GetState(t.Context(), "ns", "key", driver.FromStorage, driver.FromBoth)
	require.ErrorContains(t, err, "a single getoption is supported")
	_, err = i.GetStateMetadata(t.Context(), "ns", "key", driver.GetStateOpt(15))
	require.ErrorContains(t, err, "invalid get option")
	_, err = i.GetState(t.Context(), "ns", "key", driver.FromStorage)
	require.NoError(t, err)
}

// Namespaces includes a namespace the RWSet only writes metadata in.
func TestInspectorNamespacesIncludesMetadataWrites(t *testing.T) {
	t.Parallel()
	i := newTestInspector()
	i.Rws.ReadSet.Add("reads", "key", nil)
	require.NoError(t, i.Rws.MetaWriteSet.Add("metadata", "key", map[string][]byte{"m": []byte("1")}))

	require.ElementsMatch(t, []vstore.Namespace{"reads", "metadata"}, i.Namespaces())
}
