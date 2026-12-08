/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	drivertesting "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/testing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

func newBindingStoreForTests(tb testing.TB) *BindingStore {
	tb.Helper()

	pgConnStr := setupDB(tb)
	tb.Log("postgres ready")

	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource: pgConnStr,
	}))
	db, err := NewPersistenceWithOpts(tb.Context(), cp, NewDbProvider(), "", NewBindingStore)
	require.NoError(tb, err)
	return db
}

func TestPutBindingsMultipleEphemeralsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsMultipleEphemeralsCommon(t, db.BindingStore)
}

func TestManyManyPutBindingsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestManyManyPutBindingsCommon(t, db.BindingStore)
}

func TestPutBindingsRefusesKnownLongTermAsEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsRefusesKnownLongTermAsEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsConflictKeepsRowAndReturnsNilPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsConflictKeepsRowAndReturnsNilCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowRemoteRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsDoesNotFollowRemoteRedirectCommon(t, db.BindingStore)
}

func TestPutBindingsDoesNotFollowPreUpgradeRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsDoesNotFollowPreUpgradeRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingReplacesPlantedRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestReplaceBindingReplacesPlantedRowCommon(t, db.BindingStore)
}

func TestPutBindingsConcurrentSameEphemeralPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsConcurrentSameEphemeralCommon(t, db.BindingStore)
}

func TestPutBindingsUnknownLongTermIsFirstWriteWinsPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestPutBindingsUnknownLongTermIsFirstWriteWinsCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotFollowPlantedRedirectPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestReplaceBindingDoesNotFollowPlantedRedirectCommon(t, db.BindingStore)
}

func TestReplaceBindingDoesNotRepairPlantedLongTermRowPostgres(t *testing.T) {
	t.Parallel()
	db := newBindingStoreForTests(t)
	common.TestReplaceBindingDoesNotRepairPlantedLongTermRowCommon(t, db.BindingStore)
}
