/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory_test

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// uniqueTable returns a table-name parameter that is unique on every call. The memory driver
// shares one in-memory database across the whole test process, so a fixed name would see the
// rows of earlier runs under -count=N and of other tests running in parallel. A scope part may
// hold letters, digits, '-' and '.', so the test name keeps only letters and digits and is
// joined with '-' to the random text, which is base32.
func uniqueTable(t *testing.T) string {
	t.Helper()
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, t.Name()) + "-" + rand.Text()
}

func TestNewDriver_NotNil(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	require.NotNil(t, d)
}

func TestNewDriverWithDBProvider_NotNil(t *testing.T) {
	t.Parallel()
	d := memory.NewDriverWithDBProvider(sqlite.NewDBProvider())
	require.NotNil(t, d)
}

func TestNewEndorseTx_CRUD(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	store, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "tx1"

	exists, err := store.ExistData(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutData(ctx, key, []byte("payload"))
	require.NoError(t, err)

	exists, err = store.ExistData(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetData(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("payload"), val)
}

func TestNewMetadata_CRUD(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	store, err := d.NewMetadata(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "meta1"

	exists, err := store.ExistData(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutData(ctx, key, []byte("meta-value"))
	require.NoError(t, err)

	exists, err = store.ExistData(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetData(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("meta-value"), val)
}

func TestNewEnvelope_CRUD(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	store, err := d.NewEnvelope(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "env1"

	exists, err := store.ExistData(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutData(ctx, key, []byte("env-data"))
	require.NoError(t, err)

	exists, err = store.ExistData(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetData(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("env-data"), val)
}

// TestStoreWriteRules verifies that each New method returns the store of its write rule: the
// envelope and endorse-tx stores refuse different bytes under a key, and the metadata store
// keeps the first value.
func TestStoreWriteRules(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	for _, tc := range []struct {
		name      string
		open      func(context.Context, vstore.PersistenceName, ...string) (driver.KeyDataStore, error)
		writeOnce bool
	}{
		{"envelope", d.NewEnvelope, true},
		{"endorsetx", d.NewEndorseTx, true},
		{"metadata", d.NewMetadata, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, err := tc.open(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
			require.NoError(t, err)

			require.NoError(t, store.PutData(t.Context(), "k", []byte("first")))
			require.NoError(t, store.PutData(t.Context(), "k", []byte("first")))
			err = store.PutData(t.Context(), "k", []byte("second"))
			if tc.writeOnce {
				require.ErrorIs(t, err, vstore.ErrConflict)
			} else {
				require.NoError(t, err)
			}

			val, err := store.GetData(t.Context(), "k")
			require.NoError(t, err)
			require.Equal(t, []byte("first"), val)
		})
	}
}

func TestNewVault_CRUD(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	store, err := d.NewVault(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	txID := "tx1"

	// Confirm clean state before writing
	status, err := store.GetTxStatus(ctx, txID)
	require.NoError(t, err)
	require.Nil(t, status)

	// Write status
	err = store.SetStatuses(ctx, driver.TxStatusValid, "ok", txID)
	require.NoError(t, err)

	// Read status
	status, err = store.GetTxStatus(ctx, txID)
	require.NoError(t, err)
	require.NotNil(t, status)
	require.Equal(t, driver.TxStatusValid, status.Code)
}

func TestNewEndorseTx_MultipleInstances(t *testing.T) {
	t.Parallel()
	d := memory.NewDriver()
	table := uniqueTable(t)

	store1, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()+"_1"), table, "alpha")
	require.NoError(t, err)

	store2, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()+"_2"), table, "beta")
	require.NoError(t, err)

	ctx := t.Context()
	require.NoError(t, store1.PutData(ctx, "k", []byte("v1")))
	require.NoError(t, store2.PutData(ctx, "k", []byte("v2")))

	val1, err := store1.GetData(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), val1)

	val2, err := store2.GetData(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, []byte("v2"), val2)
}
