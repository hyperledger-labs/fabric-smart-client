/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// TestKeyDataStoresSQLite runs sqlstoretest.TestKeyDataStore for each key-data store
// on a SQLite file database. The envelope and endorsement-transaction stores are
// write-once; the metadata store keeps the first value.
func TestKeyDataStoresSQLite(t *testing.T) {
	t.Parallel()

	dataSource := "file:" + filepath.Join(t.TempDir(), "stores.sqlite") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: dataSource}))
	dbProvider := vsqlite.NewDBProvider()

	for name, tc := range map[string]struct {
		open   func(*testing.T) sqlstoretest.KeyDataStore
		strict bool
	}{
		"Envelope": {strict: true, open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := vsqlite.NewPersistence(t.Context(), cp, dbProvider, "", sqlite.NewEnvelopeStore)
			require.NoError(t, err)
			return sqlstoretest.KeyDataStore{Get: s.GetEnvelope, Exists: s.ExistsEnvelope, Put: s.PutEnvelope}
		}},
		"EndorseTx": {strict: true, open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := vsqlite.NewPersistence(t.Context(), cp, dbProvider, "", sqlite.NewEndorseTxStore)
			require.NoError(t, err)
			return sqlstoretest.KeyDataStore{Get: s.GetEndorseTx, Exists: s.ExistsEndorseTx, Put: s.PutEndorseTx}
		}},
		"Metadata": {open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := vsqlite.NewPersistence(t.Context(), cp, dbProvider, "", sqlite.NewMetadataStore)
			require.NoError(t, err)
			return sqlstoretest.KeyDataStore{Get: s.GetMetadata, Exists: s.ExistMetadata, Put: s.PutMetadata}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sqlstoretest.TestKeyDataStore(t, tc.open(t), tc.strict)
		})
	}
}

// openEndorseTxContract returns an endorse-tx store on a SQLite table that exists before the
// store is versioned, so that its required contract step is pending until the returned
// Contract runs it.
func openEndorseTxContract(t *testing.T) sqlstoretest.EndorseTxContract {
	t.Helper()
	ds := "file:" + filepath.Join(t.TempDir(), "etx.sqlite")
	dbp := vsqlite.NewDBProvider()
	rw, err := dbp.Get(t.Context(), vsqlite.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlstore.NewTableName("")
	require.NoError(t, err)
	unversioned, err := sqlite.NewEndorseTxStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: ds}))
	return sqlstoretest.EndorseTxContract{
		Store:        sqlstoretest.KeyDataStore{Get: unversioned.GetEndorseTx, Exists: unversioned.ExistsEndorseTx, Put: unversioned.PutEndorseTx},
		DB:           rw.WriteDB,
		Table:        unversioned.StoreName(),
		Step:         unversioned.Steps()[1].Go,
		PlatformStep: unversioned.Steps()[2].Go,
		FabricStep:   unversioned.Steps()[3].Go,
		MigrateSteps: func(n int, opts ...migrate.Option) error {
			// Its own pool: Migrate ties a store to one type per database handle, and an older
			// binary is another process.
			older, err := vsqlite.NewDBProvider().Get(t.Context(), vsqlite.Opts{DataSource: ds, MaxIdleConns: 2})
			if err != nil {
				return err
			}
			t.Cleanup(func() {
				_ = older.WriteDB.Close()
				_ = older.ReadDB.Close()
			})
			return migrate.Migrate(t.Context(), older.WriteDB, migrate.SQLite, "", sqlstoretest.FirstSteps(unversioned, n), opts...)
		},
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.SQLite, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewEndorseTxStore)
			return err
		},
	}
}

func TestEndorseTxStepKeepsConcurrentWriteSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxStepKeepsConcurrentWrite(t, openEndorseTxContract(t))
}

func TestEndorseTxContractStepSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxContractStep(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformContractSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformContract(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformStepRetiredNameSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformStepRetiredName(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformStepSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformStep(t, openEndorseTxContract(t))
}

func TestEndorseTxFabricContractSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxFabricContract(t, openEndorseTxContract(t))
}

func TestEndorseTxFabricStepSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxFabricStep(t, openEndorseTxContract(t))
}

func TestEndorseTxWritesAfterContractSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxWritesAfterContract(t, openEndorseTxContract(t))
}

// openVaultContract returns a vault on SQLite tables that exist before the vault is versioned,
// so that its required contract step is pending until the returned Contract runs it.
func openVaultContract(t *testing.T) sqlstoretest.VaultContract {
	t.Helper()
	ds := "file:" + filepath.Join(t.TempDir(), "vault.sqlite")
	dbp := vsqlite.NewDBProvider()
	rw, err := dbp.Get(t.Context(), vsqlite.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlstore.NewTableName("")
	require.NoError(t, err)
	unversioned, err := sqlite.NewVaultStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: ds}))
	return sqlstoretest.VaultContract{
		Store: unversioned,
		DB:    rw.WriteDB,
		Table: unversioned.StoreName(),
		Step:  unversioned.Steps()[1].Go,
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.SQLite, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewVaultStore)
			return err
		},
	}
}

func TestVaultMetadataContractStepSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultMetadataContractStep(t, openVaultContract(t))
}

func TestVaultMetadataStepKeepsConcurrentWriteSQLite(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultMetadataStepKeepsConcurrentWrite(t, openVaultContract(t))
}
