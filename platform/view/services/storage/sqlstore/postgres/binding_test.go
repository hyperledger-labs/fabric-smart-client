/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	idpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

func newBindingStoreForTests(tb testing.TB) *idpostgres.BindingStore {
	tb.Helper()

	pgConnStr := setupDB(tb)
	tb.Log("postgres ready")

	cp := NewConfigReader(storagetest.Persistences(Config{
		DataSource: pgConnStr,
	}))
	db, err := NewPersistence(tb.Context(), cp, NewDBProvider(), "", idpostgres.NewBindingStore)
	require.NoError(tb, err)
	return db
}

func TestPutBindingsMultipleEphemeralsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsMultipleEphemerals(t, db.BindingStore)
}

func TestManyManyPutBindingsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestManyManyPutBindings(t, db.BindingStore)
}

func TestPutBindingsRefusesKnownLongTermAsEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsRefusesKnownLongTermAsEphemeral(t, db.BindingStore)
}

func TestPutBindingsConflictKeepsRowAndReturnsNilPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConflictKeepsRowAndReturnsNil(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowRemoteRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowRemoteRedirect(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowPreUpgradeRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowPreUpgradeRedirect(t, db.BindingStore)
}

func TestReplaceBindingReplacesPlantedRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingReplacesPlantedRow(t, db.BindingStore)
}

func TestPutBindingsConcurrentSameEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConcurrentSameEphemeral(t, db.BindingStore)
}

func TestPutBindingsUnknownLongTermIsFirstWriteWinsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsUnknownLongTermIsFirstWriteWins(t, db.BindingStore)
}

func TestReplaceBindingDoesNotFollowPlantedRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotFollowPlantedRedirect(t, db.BindingStore)
}

func TestReplaceBindingDoesNotRepairPlantedLongTermRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotRepairPlantedLongTermRow(t, db.BindingStore)
}
