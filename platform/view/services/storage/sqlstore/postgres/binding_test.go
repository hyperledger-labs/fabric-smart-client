/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/drivertest"
)

func newBindingStoreForTests(tb testing.TB) *ipostgres.BindingStore {
	tb.Helper()

	pgConnStr := setupDB(tb)
	tb.Log("postgres ready")

	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource: pgConnStr,
	}))
	db, err := NewPersistence(tb.Context(), cp, NewDBProvider(), "", ipostgres.NewBindingStore)
	require.NoError(tb, err)
	return db
}

func TestPutBindingsMultipleEphemeralsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsMultipleEphemeralsCommon(t, db.BindingStore)
}

func TestManyManyPutBindingsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestManyManyPutBindingsCommon(t, db.BindingStore)
}

func TestPutBindingsRefusesKnownLongTermAsEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsRefusesKnownLongTermAsEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsConflictKeepsRowAndReturnsNilPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConflictKeepsRowAndReturnsNilCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowRemoteRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowRemoteRedirectCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowPreUpgradeRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsDoesNotFollowPreUpgradeRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingReplacesPlantedRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingReplacesPlantedRowCommon(t, db.BindingStore)
}

func TestPutBindingsConcurrentSameEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsConcurrentSameEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsUnknownLongTermIsFirstWriteWinsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestPutBindingsUnknownLongTermIsFirstWriteWinsCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotFollowPlantedRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotFollowPlantedRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotRepairPlantedLongTermRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	sqlstoretest.TestReplaceBindingDoesNotRepairPlantedLongTermRowCommon(t, db.BindingStore)
}
