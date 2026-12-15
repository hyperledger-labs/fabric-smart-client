/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// TestKeyDataStoresPostgres runs sqlstoretest.TestKeyDataStore for each key-data store
// on a schema created on a real Postgres. The envelope and
// endorsement-transaction stores are write-once; the metadata store keeps the
// first value.
func TestKeyDataStoresPostgres(t *testing.T) {
	t.Parallel()

	pgConnStr := postgrestest.NewTestDB(t)

	cp := postgres.NewConfigReader(storagetest.Persistences(postgres.Config{DataSource: pgConnStr}))
	dbProvider := postgres.NewDBProvider()

	for name, tc := range map[string]struct {
		open   func(*testing.T) sqlstoretest.KeyDataStore
		strict bool
	}{
		"Envelope": {strict: true, open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := postgres.NewPersistence(t.Context(), cp, dbProvider, "", NewEnvelopeStore)
			require.NoError(t, err)
			return sqlstoretest.KeyDataStore{Get: s.GetEnvelope, Exists: s.ExistsEnvelope, Put: s.PutEnvelope}
		}},
		"EndorseTx": {strict: true, open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := postgres.NewPersistence(t.Context(), cp, dbProvider, "", NewEndorseTxStore)
			require.NoError(t, err)
			return sqlstoretest.KeyDataStore{Get: s.GetEndorseTx, Exists: s.ExistsEndorseTx, Put: s.PutEndorseTx}
		}},
		"Metadata": {open: func(t *testing.T) sqlstoretest.KeyDataStore {
			t.Helper()
			s, err := postgres.NewPersistence(t.Context(), cp, dbProvider, "", NewMetadataStore)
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

// openEndorseTxContract returns an endorse-tx store on a Postgres table that exists before the
// store is versioned, so that its required contract step is pending until the returned
// Contract runs it.
func openEndorseTxContract(t *testing.T) sqlstoretest.EndorseTxContract {
	t.Helper()
	ds := postgrestest.NewTestDB(t)
	dbp := postgres.NewDBProvider()
	rw, err := dbp.Get(t.Context(), postgres.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlstore.NewTableName("")
	require.NoError(t, err)
	unversioned, err := NewEndorseTxStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := postgres.NewConfigReader(storagetest.Persistences(postgres.Config{DataSource: ds}))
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
			older, err := postgres.NewDBProvider().Get(t.Context(), postgres.Opts{DataSource: ds, MaxIdleConns: 2})
			if err != nil {
				return err
			}
			t.Cleanup(func() {
				_ = older.WriteDB.Close()
				_ = older.ReadDB.Close()
			})
			return migrate.Migrate(t.Context(), older.WriteDB, migrate.Postgres, "", sqlstoretest.FirstSteps(unversioned, n), opts...)
		},
		Concurrent: rw.WriteDB,
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.Postgres, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := postgres.NewPersistence(t.Context(), cp, dbp, "", NewEndorseTxStore)
			return err
		},
	}
}

func TestEndorseTxStepKeepsConcurrentWritePostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxStepKeepsConcurrentWrite(t, openEndorseTxContract(t))
}

func TestEndorseTxContractStepPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxContractStep(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformContractPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformContract(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformStepRetiredNamePostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformStepRetiredName(t, openEndorseTxContract(t))
}

func TestEndorseTxPlatformStepPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxPlatformStep(t, openEndorseTxContract(t))
}

func TestEndorseTxFabricContractPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxFabricContract(t, openEndorseTxContract(t))
}

func TestEndorseTxFabricStepPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxFabricStep(t, openEndorseTxContract(t))
}

func TestEndorseTxWritesAfterContractPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestEndorseTxWritesAfterContract(t, openEndorseTxContract(t))
}

// openVaultContract returns a vault on Postgres tables that exist before the vault is versioned,
// so that its required contract step is pending until the returned Contract runs it.
func openVaultContract(t *testing.T) sqlstoretest.VaultContract {
	t.Helper()
	ds := postgrestest.NewTestDB(t)
	dbp := postgres.NewDBProvider()
	rw, err := dbp.Get(t.Context(), postgres.Opts{DataSource: ds, MaxIdleConns: 2})
	require.NoError(t, err)
	table, err := sqlstore.NewTableName("")
	require.NoError(t, err)
	unversioned, err := NewVaultStore(rw, table)
	require.NoError(t, err)
	require.NoError(t, unversioned.CreateSchema(t.Context()))

	cp := postgres.NewConfigReader(storagetest.Persistences(postgres.Config{DataSource: ds}))
	return sqlstoretest.VaultContract{
		Store:      unversioned,
		DB:         rw.WriteDB,
		Table:      unversioned.StoreName(),
		Step:       unversioned.Steps()[1].Go,
		Concurrent: rw.WriteDB,
		Contract: func() error {
			return migrate.Migrate(t.Context(), rw.WriteDB, migrate.Postgres, "", unversioned, migrate.WithContract())
		},
		Open: func() error {
			_, err := postgres.NewPersistence(t.Context(), cp, dbp, "", NewVaultStore)
			return err
		},
	}
}

func TestVaultMetadataContractStepPostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultMetadataContractStep(t, openVaultContract(t))
}

func TestVaultMetadataStepKeepsConcurrentWritePostgres(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultMetadataStepKeepsConcurrentWrite(t, openVaultContract(t))
}
