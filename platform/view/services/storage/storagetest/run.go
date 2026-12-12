/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storagetest

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// Run tests the driver that newDriver returns, as a subtest per case. Each
// key-value case gets a store from a fresh driver's NewKVS and closes it;
// the key-value cases leave no keys behind, so newDriver may return drivers
// that share one database. The scope case checks that two key-value stores of
// one persistence with different scopes do not see each other's keys. The binding, signer-info and audit-info cases open
// their store with and without table name params and check the contract of
// its interface in [driver]; they leave rows keyed by the test name.
func Run(t *testing.T, newDriver func(t *testing.T) driver.Driver) {
	t.Helper()

	for _, c := range slices.Concat(sqlstoretest.Cases, sqlstoretest.UnversionedCases) {
		t.Run("KVS/"+c.Name, func(t *testing.T) {
			kvs, err := newDriver(t).NewKVS(t.Context(), driver.StoreSpec{})
			require.NoError(t, err)
			defer func() { require.NoError(t, kvs.Close()) }()
			c.Fn(t, kvs)
		})
	}

	t.Run("KVS/Scope", func(t *testing.T) { testKVSScope(t, newDriver(t)) })

	for _, params := range [][]string{nil, {"alice", "bob"}} {
		suffix := "/" + strings.Join(params, "_")
		t.Run("Binding"+suffix, func(t *testing.T) { testBinding(t, newDriver(t), params) })
		t.Run("SignerInfo"+suffix, func(t *testing.T) { testSignerInfo(t, newDriver(t), params) })
		t.Run("AuditInfo"+suffix, func(t *testing.T) { testAuditInfo(t, newDriver(t), params) })
	}
}

// identities returns two identities no other test of the process uses.
func identities(t *testing.T) (alice, bob view.Identity) {
	t.Helper()
	return view.Identity(t.Name() + "/alice"), view.Identity(t.Name() + "/bob")
}

func testBinding(t *testing.T, d driver.Driver, params []string) {
	t.Helper()
	s, err := d.NewBinding(t.Context(), driver.StoreSpec{Scope: params})
	require.NoError(t, err)
	longTerm, ephemeral := identities(t)

	require.NoError(t, s.PutBindings(t.Context(), longTerm, ephemeral))
	got, err := s.GetLongTerm(t.Context(), ephemeral)
	require.NoError(t, err)
	assert.Equal(t, longTerm, got)
	same, err := s.HaveSameBinding(t.Context(), longTerm, ephemeral)
	require.NoError(t, err)
	assert.True(t, same)
}

// testSignerInfo checks that only signers that were put are reported as
// existing, and that putting one twice is not an error.
func testSignerInfo(t *testing.T, d driver.Driver, params []string) {
	t.Helper()
	s, err := d.NewSignerInfo(t.Context(), driver.StoreSpec{Scope: params})
	require.NoError(t, err)
	alice, bob := identities(t)

	require.NoError(t, s.PutSigner(t.Context(), alice))
	require.NoError(t, s.PutSigner(t.Context(), alice), "putting an existing signer is not an error")

	existing, err := s.FilterExistingSigners(t.Context(), alice, bob)
	require.NoError(t, err)
	assert.Equal(t, []view.Identity{alice}, existing)
}

// testAuditInfo checks that putting the stored audit info again is not an
// error, and that putting different audit info returns driver.ErrConflict and
// keeps the first value.
func testAuditInfo(t *testing.T, d driver.Driver, params []string) {
	t.Helper()
	s, err := d.NewAuditInfo(t.Context(), driver.StoreSpec{Scope: params})
	require.NoError(t, err)
	alice, bob := identities(t)
	// Not valid UTF-8 and containing a NUL, so a column that is not binary rejects it.
	info := []byte{0x00, 0xff, 'a'}

	require.NoError(t, s.PutAuditInfo(t.Context(), alice, info))
	require.NoError(t, s.PutAuditInfo(t.Context(), alice, info), "putting the stored audit info again is not an error")
	require.ErrorIs(t, s.PutAuditInfo(t.Context(), alice, []byte("other")), driver.ErrConflict)

	got, err := s.GetAuditInfo(t.Context(), alice)
	require.NoError(t, err)
	assert.Equal(t, info, got, "the first put wins")

	unknown, err := s.GetAuditInfo(t.Context(), bob)
	require.NoError(t, err)
	assert.Empty(t, unknown, "an identity with no audit info returns nothing")
}

// testKVSScope writes a key through a store of one scope and checks that a store of the same
// persistence under another scope does not see it.
func testKVSScope(t *testing.T, d driver.Driver) {
	t.Helper()
	a, err := d.NewKVS(t.Context(), driver.StoreSpec{Scope: []string{"scopea"}})
	require.NoError(t, err)
	defer func() { require.NoError(t, a.Close()) }()
	b, err := d.NewKVS(t.Context(), driver.StoreSpec{Scope: []string{"scopeb"}})
	require.NoError(t, err)
	defer func() { require.NoError(t, b.Close()) }()

	require.NoError(t, a.SetState(t.Context(), "ns", "key", []byte("value")))
	defer func() { require.NoError(t, a.DeleteState(t.Context(), "ns", "key")) }()
	v, err := b.GetState(t.Context(), "ns", "key")
	require.NoError(t, err)
	require.Nil(t, v, "a store of another scope sees the key")
	v, err = a.GetState(t.Context(), "ns", "key")
	require.NoError(t, err)
	require.Equal(t, []byte("value"), v)
}
