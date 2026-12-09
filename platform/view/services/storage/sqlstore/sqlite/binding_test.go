/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"fmt"
	"path"
	"testing"

	"github.com/stretchr/testify/require"

	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlstoretest"
)

func newBindingStoreForTests(tb testing.TB) *isqlite.BindingStore {
	tb.Helper()

	tempDir := tb.TempDir()
	o := Opts{
		DataSource: fmt.Sprintf("file:%s.sqlite?_pragma=busy_timeout(1000)", path.Join(tempDir, "benchmark")),
	}
	dbs, err := open(tb.Context(), o)
	require.NoError(tb, err)
	db, err := isqlite.NewBindingStore(dbs, func(string) (string, error) { return "fsc_bind", nil })
	require.NoError(tb, err)
	require.NoError(tb, db.CreateSchema(tb.Context()))
	return db
}

func TestPutBindingsMultipleEphemeralsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsMultipleEphemeralsCommon(t, db.BindingStore)
}

func TestManyManyPutBindingsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestManyManyPutBindingsCommon(t, db.BindingStore)
}

func TestPutBindingsRefusesKnownLongTermAsEphemeralSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsRefusesKnownLongTermAsEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsConflictKeepsRowAndReturnsNilSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConflictKeepsRowAndReturnsNilCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowRemoteRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowRemoteRedirectCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowPreUpgradeRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowPreUpgradeRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingReplacesPlantedRowSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingReplacesPlantedRowCommon(t, db.BindingStore)
}

func TestPutBindingsConcurrentSameEphemeralSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConcurrentSameEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsUnknownLongTermIsFirstWriteWinsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsUnknownLongTermIsFirstWriteWinsCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotFollowPlantedRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotFollowPlantedRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotRepairPlantedLongTermRowSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotRepairPlantedLongTermRowCommon(t, db.BindingStore)
}
