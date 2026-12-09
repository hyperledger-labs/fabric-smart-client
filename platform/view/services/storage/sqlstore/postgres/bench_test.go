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

func BenchmarkReadExistingPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistence(b.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.ReadExisting(b, db)
}

func BenchmarkReadNonExistingPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistence(b.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.ReadNonExisting(b, db)
}

func BenchmarkWriteOnePostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistence(b.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.WriteOne(b, db)
}

func BenchmarkWriteManyPostgres(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	db, err := NewPersistence(b.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.WriteMany(b, db)
}

func BenchmarkWriteManyPostgresWithIdle(b *testing.B) {
	pgConnStr := setupDB(b)
	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
		MaxIdleConns: new(50),
	}))
	db, err := NewPersistence(b.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.WriteParallel(b, db)
}
