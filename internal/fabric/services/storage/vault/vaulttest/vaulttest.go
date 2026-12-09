/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package vaulttest opens vault stores for tests: in memory, on SQLite, and on a database of
// the test package's shared Postgres container. Production code must not import it, as it
// links the Docker client.
package vaulttest

import (
	"context"
	"fmt"
	"path"
	"testing"

	mem "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/drivertest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/mock"
	dbpostgres "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	dbsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// OpenMemoryVault returns a vault store on an in-memory SQLite database; params name its tables.
func OpenMemoryVault(ctx context.Context, params ...string) (driver.VaultStore, error) {
	return vault.NewStore(ctx, "", multiplexed.NewDriver(&mock.Config{}, mem.NewNamedDriver(dbsqlite.NewDBProvider())), params...)
}

// OpenSqliteVault returns a vault store on the SQLite file key.sqlite in tempDir.
func OpenSqliteVault(ctx context.Context, key, tempDir string) (driver.VaultStore, error) {
	cp := dbsqlite.NewConfigReader(drivertest.MockConfig(dbsqlite.Config{
		DataSource: fmt.Sprintf("%s.sqlite", path.Join(tempDir, key)),
	}))
	return dbsqlite.NewPersistence(ctx, cp, dbsqlite.NewDBProvider(), "", sqlite.NewVaultStore)
}

// RunTests runs m through postgrestest.RunTests, for a package whose tests call
// OpenTestPostgresVault:
//
//	func TestMain(m *testing.M) { os.Exit(vaulttest.RunTests(m)) }
func RunTests(m *testing.M) int {
	return postgrestest.RunTests(m)
}

// OpenTestPostgresVault returns a vault store on a new, empty database of the package's
// shared Postgres container (see postgrestest.NewTestDB). The store is closed and the
// database dropped when tb finishes.
func OpenTestPostgresVault(tb testing.TB) driver.VaultStore {
	tb.Helper()
	cp := dbpostgres.NewConfigReader(drivertest.MockConfig(dbpostgres.Config{
		DataSource:   postgrestest.NewTestDB(tb),
		MaxOpenConns: 50,
	}))
	store, err := dbpostgres.NewPersistence(tb.Context(), cp, dbpostgres.NewDBProvider(), "", postgres.NewVaultStore)
	if err != nil {
		tb.Fatalf("opening the Postgres vault: %v", err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	return store
}

// OpenPostgresVault starts a Postgres container of its own and returns a vault store on it,
// and a function that removes the container. A test that needs no server of its own uses
// OpenTestPostgresVault.
func OpenPostgresVault(ctx context.Context, name string) (driver.VaultStore, func(), error) {
	cfg := postgrestest.DefaultConfig(postgrestest.WithDBName(fmt.Sprintf("%s-db", name)))
	terminate, pgConnStr, err := postgrestest.StartPostgres(ctx, cfg, nil)
	if err != nil {
		return nil, nil, err
	}

	cp := dbpostgres.NewConfigReader(drivertest.MockConfig(dbpostgres.Config{
		DataSource:   pgConnStr,
		MaxOpenConns: 50,
	}))
	persistence, err := dbpostgres.NewPersistence(ctx, cp, dbpostgres.NewDBProvider(), "", postgres.NewVaultStore)
	if err != nil {
		terminate()
		return nil, nil, err
	}
	return persistence, terminate, nil
}
