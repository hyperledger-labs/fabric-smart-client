/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mem_test

import (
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
// hold letters, digits, '-' and '.', so the test name and the random text keep only letters
// and digits and are joined with '-'.
func uniqueTable(t *testing.T) string {
	t.Helper()
	alnum := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return r
			}
			return -1
		}, s)
	}
	return alnum(t.Name()) + "-" + alnum(rand.Text())
}

func TestNewDriver_NotNil(t *testing.T) {
	t.Parallel()
	d := mem.NewDriver()
	require.NotNil(t, d)
}

func TestNewDriverWithDBProvider_NotNil(t *testing.T) {
	t.Parallel()
	d := mem.NewDriverWithDBProvider(sqlite.NewDBProvider())
	require.NotNil(t, d)
}

func TestNewEndorseTx_CRUD(t *testing.T) {
	t.Parallel()
	d := mem.NewDriver()
	store, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "tx1"

	exists, err := store.ExistsEndorseTx(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutEndorseTx(ctx, key, []byte("payload"))
	require.NoError(t, err)

	exists, err = store.ExistsEndorseTx(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetEndorseTx(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("payload"), val)
}

func TestNewMetadata_CRUD(t *testing.T) {
	t.Parallel()
	d := mem.NewDriver()
	store, err := d.NewMetadata(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "meta1"

	exists, err := store.ExistMetadata(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutMetadata(ctx, key, []byte("meta-value"))
	require.NoError(t, err)

	exists, err = store.ExistMetadata(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetMetadata(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("meta-value"), val)
}

func TestNewEnvelope_CRUD(t *testing.T) {
	t.Parallel()
	d := mem.NewDriver()
	store, err := d.NewEnvelope(t.Context(), vstore.PersistenceName(t.Name()), uniqueTable(t))
	require.NoError(t, err)
	require.NotNil(t, store)

	ctx := t.Context()
	key := "env1"

	exists, err := store.ExistsEnvelope(ctx, key)
	require.NoError(t, err)
	require.False(t, exists)

	err = store.PutEnvelope(ctx, key, []byte("env-data"))
	require.NoError(t, err)

	exists, err = store.ExistsEnvelope(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)

	val, err := store.GetEnvelope(ctx, key)
	require.NoError(t, err)
	require.Equal(t, []byte("env-data"), val)
}

func TestNewVault_CRUD(t *testing.T) {
	t.Parallel()
	d := mem.NewDriver()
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
	d := mem.NewDriver()
	table := uniqueTable(t)

	store1, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()+"_1"), table, "alpha")
	require.NoError(t, err)

	store2, err := d.NewEndorseTx(t.Context(), vstore.PersistenceName(t.Name()+"_2"), table, "beta")
	require.NoError(t, err)

	ctx := t.Context()
	require.NoError(t, store1.PutEndorseTx(ctx, "k", []byte("v1")))
	require.NoError(t, store2.PutEndorseTx(ctx, "k", []byte("v2")))

	val1, err := store1.GetEndorseTx(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), val1)

	val2, err := store2.GetEndorseTx(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, []byte("v2"), val2)
}
