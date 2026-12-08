/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	fsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	drivertesting "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/testing"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

// TestKeyDataStoresSQLite runs common.TestKeyDataStore for each key-data store
// on a SQLite file database. The envelope and endorsement-transaction stores are
// write-once; the metadata store keeps the first value.
func TestKeyDataStoresSQLite(t *testing.T) {
	t.Parallel()

	dataSource := "file:" + filepath.Join(t.TempDir(), "stores.sqlite") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	cp := sqlite.NewConfigProvider(drivertesting.MockConfig(sqlite.Config{DataSource: dataSource}))
	dbProvider := sqlite.NewDbProvider()

	for name, tc := range map[string]struct {
		open   func(*testing.T) common.KeyDataStore
		strict bool
	}{
		"Envelope": {strict: true, open: func(t *testing.T) common.KeyDataStore {
			t.Helper()
			s, err := sqlite.NewPersistenceWithOpts(t.Context(), cp, dbProvider, "", fsqlite.NewEnvelopeStore)
			require.NoError(t, err)
			return common.KeyDataStore{Get: s.GetEnvelope, Exists: s.ExistsEnvelope, Put: s.PutEnvelope}
		}},
		"EndorseTx": {strict: true, open: func(t *testing.T) common.KeyDataStore {
			t.Helper()
			s, err := sqlite.NewPersistenceWithOpts(t.Context(), cp, dbProvider, "", fsqlite.NewEndorseTxStore)
			require.NoError(t, err)
			return common.KeyDataStore{Get: s.GetEndorseTx, Exists: s.ExistsEndorseTx, Put: s.PutEndorseTx}
		}},
		"Metadata": {open: func(t *testing.T) common.KeyDataStore {
			t.Helper()
			s, err := sqlite.NewPersistenceWithOpts(t.Context(), cp, dbProvider, "", fsqlite.NewMetadataStore)
			require.NoError(t, err)
			return common.KeyDataStore{Get: s.GetMetadata, Exists: s.ExistMetadata, Put: s.PutMetadata}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			common.TestKeyDataStore(t, tc.open(t), tc.strict)
		})
	}
}

// openEndorseTxContract returns an endorse-tx store on a SQLite table that exists before the
// store is versioned, so that its required contract step is pending until the returned
// Contract runs it.
func openEndorseTxContract(t *testing.T) common.EndorseTxContract {
	t.Helper()
	ds := "file:" + filepath.Join(t.TempDir(), "etx.sqlite")
	dbp := sqlite.NewDbProvider()
	rw, err := dbp.Get(t.Context(), sqlite.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlcommon.NewTableName("")
	require.NoError(t, err)
	unversioned, err := fsqlite.NewEndorseTxStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := sqlite.NewConfigProvider(drivertesting.MockConfig(sqlite.Config{DataSource: ds}))
	return common.EndorseTxContract{
		Store:        common.KeyDataStore{Get: unversioned.GetEndorseTx, Exists: unversioned.ExistsEndorseTx, Put: unversioned.PutEndorseTx},
		DB:           rw.WriteDB,
		Table:        unversioned.StoreName(),
		Step:         unversioned.Steps()[1].Go,
		PlatformStep: unversioned.Steps()[2].Go,
		MigrateSteps: func(n int, opts ...migrate.Option) error {
			// Its own pool: Migrate ties a store to one type per database handle, and an older
			// binary is another process.
			older, err := sqlite.NewDbProvider().Get(t.Context(), sqlite.Opts{DataSource: ds, MaxIdleConns: 2})
			if err != nil {
				return err
			}
			t.Cleanup(func() {
				_ = older.WriteDB.Close()
				_ = older.ReadDB.Close()
			})
			return migrate.Migrate(t.Context(), older.WriteDB, migrate.SQLite, "", common.FirstSteps(unversioned, n), opts...)
		},
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.SQLite, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := sqlite.NewPersistenceWithOpts(t.Context(), cp, dbp, "", fsqlite.NewEndorseTxStore)
			return err
		},
	}
}

func TestEndorseTxStepKeepsConcurrentWriteSQLite(t *testing.T) {
	t.Parallel()
	common.TestEndorseTxStepKeepsConcurrentWrite(t, openEndorseTxContract(t))
}

func TestEndorseTxContractStepSQLite(t *testing.T) {
	t.Parallel()
	common.TestEndorseTxContractStep(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformContractSQLite(t *testing.T) {
	t.Parallel()
	common.TestEndorseTxPlatformContract(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformStepSQLite(t *testing.T) {
	t.Parallel()
	common.TestEndorseTxPlatformStep(t, openEndorseTxContract(t))
}

func TestEndorseTxWritesAfterContractSQLite(t *testing.T) {
	t.Parallel()
	common.TestEndorseTxWritesAfterContract(t, openEndorseTxContract(t))
}

// openVaultContract returns a vault on SQLite tables that exist before the vault is versioned,
// so that its required contract step is pending until the returned Contract runs it.
func openVaultContract(t *testing.T) common.VaultContract {
	t.Helper()
	ds := "file:" + filepath.Join(t.TempDir(), "vault.sqlite")
	dbp := sqlite.NewDbProvider()
	rw, err := dbp.Get(t.Context(), sqlite.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlcommon.NewTableName("")
	require.NoError(t, err)
	unversioned, err := fsqlite.NewVaultStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := sqlite.NewConfigProvider(drivertesting.MockConfig(sqlite.Config{DataSource: ds}))
	return common.VaultContract{
		Store: unversioned,
		DB:    rw.WriteDB,
		Table: unversioned.StoreName(),
		Step:  unversioned.Steps()[1].Go,
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.SQLite, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := sqlite.NewPersistenceWithOpts(t.Context(), cp, dbp, "", fsqlite.NewVaultStore)
			return err
		},
	}
}

func TestVaultMetadataContractStepSQLite(t *testing.T) {
	t.Parallel()
	common.TestVaultMetadataContractStep(t, openVaultContract(t))
}

func TestVaultMetadataStepKeepsConcurrentWriteSQLite(t *testing.T) {
	t.Parallel()
	common.TestVaultMetadataStepKeepsConcurrentWrite(t, openVaultContract(t))
}
