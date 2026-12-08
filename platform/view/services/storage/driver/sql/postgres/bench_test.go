/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	drivertesting "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/testing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

func BenchmarkReadExistingPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistenceWithOpts(b.Context(), cp, NewDbProvider(), "", NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.ReadExisting(b, db)
}

func BenchmarkReadNonExistingPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistenceWithOpts(b.Context(), cp, NewDbProvider(), "", NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.ReadNonExisting(b, db)
}

func BenchmarkWriteOnePostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistenceWithOpts(b.Context(), cp, NewDbProvider(), "", NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.WriteOne(b, db)
}

func BenchmarkWriteManyPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistenceWithOpts(b.Context(), cp, NewDbProvider(), "", NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.WriteMany(b, db)
}

func BenchmarkWriteManyPostgresWithIdle(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
		MaxIdleConns: drivercommon.CopyPtr(50),
	}))
	db, err := NewPersistenceWithOpts(b.Context(), cp, NewDbProvider(), "", NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.WriteParallel(b, db)
}
