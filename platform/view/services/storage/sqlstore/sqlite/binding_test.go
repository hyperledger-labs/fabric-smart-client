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

	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlstoretest"
)

func newBindingStoreForTests(tb testing.TB) *idsqlite.BindingStore {
	tb.Helper()

	tempDir := tb.TempDir()
	o := Opts{
		DataSource: fmt.Sprintf("file:%s.sqlite?_pragma=busy_timeout(1000)", path.Join(tempDir, "benchmark")),
	}
	dbs, err := open(tb.Context(), o)
	require.NoError(tb, err)
	db, err := idsqlite.NewBindingStore(dbs, func(string) (string, error) { return "fsc_bind", nil })
	require.NoError(tb, err)
	require.NoError(tb, db.CreateSchema(tb.Context()))
	return db
}

func TestPutBindingsMultipleEphemeralsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsMultipleEphemerals(t, db.BindingStore)
}

func TestManyManyPutBindingsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestManyManyPutBindings(t, db.BindingStore)
}

func TestPutBindingsRefusesKnownLongTermAsEphemeralSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsRefusesKnownLongTermAsEphemeral(t, db.BindingStore)
}

func TestPutBindingsConflictKeepsRowAndReturnsNilSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConflictKeepsRowAndReturnsNil(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowRemoteRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowRemoteRedirect(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowPreUpgradeRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowPreUpgradeRedirect(t, db.BindingStore)
}

func TestReplaceBindingReplacesPlantedRowSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingReplacesPlantedRow(t, db.BindingStore)
}

func TestPutBindingsConcurrentSameEphemeralSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConcurrentSameEphemeral(t, db.BindingStore)
}

func TestPutBindingsUnknownLongTermIsFirstWriteWinsSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsUnknownLongTermIsFirstWriteWins(t, db.BindingStore)
}

func TestReplaceBindingDoesNotFollowPlantedRedirectSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotFollowPlantedRedirect(t, db.BindingStore)
}

func TestReplaceBindingDoesNotRepairPlantedLongTermRowSqlite(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotRepairPlantedLongTermRow(t, db.BindingStore)
}
