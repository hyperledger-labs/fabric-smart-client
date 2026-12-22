/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package schema_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	idpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/postgres"
	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate/migratetest"
	vpostgres "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

func TestFixtureVersionsFromTestdata(t *testing.T) {
	t.Parallel()
	require.Subset(t, migratetest.FixtureVersions(t, "testdata"), []string{"v0.26.0", "v0.27.0", "v0.28.0"})

	dir := t.TempDir()
	for _, d := range []string{"v0.27.0", "v0.100.0", "v9.9.9", "steps", "v1.0"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "v1.0.0"), nil, 0o600))
	require.ElementsMatch(t, []string{"v0.27.0", "v0.100.0", "v9.9.9"}, migratetest.FixtureVersions(t, dir))
}

// fixtureDirEnv names an extra fixture directory, written by testdata/generate.sh
// outside the repository, that the fixture tests open as well. The fixtures
// workflow sets it to a fresh fixture of the latest release, so that a
// generate.go that no longer builds against a release fails CI.
const fixtureDirEnv = "FSC_FIXTURE_DIR"

// fixtureDirs returns the fixture directories the fixture tests open, keyed by
// subtest name: testdata/<version> for each of migratetest.FixtureVersions, and the
// directory in fixtureDirEnv if set.
func fixtureDirs(t *testing.T) map[string]string {
	t.Helper()
	dirs := map[string]string{}
	for _, v := range migratetest.FixtureVersions(t, "testdata") {
		dirs[v] = filepath.Join("testdata", v)
	}
	if dir := os.Getenv(fixtureDirEnv); dir != "" {
		dirs[fixtureDirEnv] = dir
	}
	return dirs
}

// vaultKeys are the keys testdata/generate.go writes to the vault.
var vaultKeys = []vstore.PKey{"plain", "\x00Token\x00alice\x00", "end" + string(utf8.MaxRune)}

// fixtureStores is one store of every FSC store type, opened at HEAD.
type fixtureStores struct {
	kvs interface {
		GetState(context.Context, vstore.Namespace, vstore.PKey) (vstore.RawValue, error)
	}
	bind interface {
		GetLongTerm(context.Context, view.Identity) (view.Identity, error)
	}
	sign interface {
		FilterExistingSigners(context.Context, ...view.Identity) ([]view.Identity, error)
	}
	aud interface {
		GetAuditInfo(context.Context, view.Identity) ([]byte, error)
	}
	etx interface {
		GetData(context.Context, string) ([]byte, error)
	}
	meta interface {
		GetData(context.Context, string) ([]byte, error)
	}
	env interface {
		GetData(context.Context, string) ([]byte, error)
	}
	vault driver.VaultStore
}

// checkRows reads back every row testdata/generate.go wrote.
func checkRows(t *testing.T, s fixtureStores) {
	t.Helper()
	ctx := t.Context()
	for _, ns := range []vstore.Namespace{"ns-a", "ns-b"} {
		got, err := s.kvs.GetState(ctx, ns, "k1")
		require.NoError(t, err)
		assert.Equal(t, vstore.RawValue("kvs-"+ns), got)
	}
	lt, err := s.bind.GetLongTerm(ctx, view.Identity("ephemeral"))
	require.NoError(t, err)
	assert.Equal(t, view.Identity("long-term"), lt)
	signers, err := s.sign.FilterExistingSigners(ctx, view.Identity("signer"), view.Identity("other"))
	require.NoError(t, err)
	assert.Equal(t, []view.Identity{view.Identity("signer")}, signers)
	info, err := s.aud.GetAuditInfo(ctx, view.Identity("audited"))
	require.NoError(t, err)
	assert.Equal(t, []byte("audit-info"), info)
	for key, get := range map[string]func(context.Context, string) ([]byte, error){"etx": s.etx.GetData, "meta": s.meta.GetData, "env": s.env.GetData} {
		got, err := get(ctx, key+"-key")
		require.NoError(t, err)
		assert.Equal(t, []byte(key), got)
	}
	for _, k := range vaultKeys {
		read, err := s.vault.GetState(ctx, "ns", k)
		require.NoError(t, err)
		require.NotNil(t, read, "vault key [%q]", k)
		assert.Equal(t, vstore.RawValue("val-"+strings.ToValidUTF8(k, "?")), read.Raw)
	}
	status, err := s.vault.GetTxStatus(ctx, "tx1")
	require.NoError(t, err)
	assert.Equal(t, driver.TxStatusValid, status.Code)
}

// runContract runs the steps of the endorse-tx store and the vault with WithContract, as
// node migrate --contract does: the current code refuses to open either while its contract
// step is pending, as it is on a database a release before v0.28 wrote. It forgets the opener
// rows of node "", which the fixture's release recorded, as an operator does once no replica
// runs that release, so that a contract step the release lacks can run.
func runContract(t *testing.T, db *sql.DB, d migrate.Dialect, stores ...migrate.Versioned) {
	t.Helper()
	for _, v := range stores {
		require.NoError(t, migrate.Migrate(t.Context(), db, d, "", v, migrate.WithContract(), migrate.WithForgetOpeners("")))
	}
}

// tableNames returns the TableName of the stores opened with params.
func tableNames(t *testing.T, params ...string) sqlstore.TableName {
	t.Helper()
	table, err := sqlstore.NewTableName("", params...)
	require.NoError(t, err)
	return table
}

// requireLatest checks that every store in s is recorded at its latest step.
func requireLatest(t *testing.T, db *sql.DB, s fixtureStores) {
	t.Helper()
	for _, store := range []any{s.kvs, s.bind, s.sign, s.aud, s.etx, s.meta, s.env, s.vault} {
		v, ok := store.(migrate.Versioned)
		require.True(t, ok, "%T is not migrate.Versioned", store)
		var version int
		require.NoError(t, db.QueryRowContext(t.Context(), "SELECT version FROM fsc_schema_versions WHERE store = $1", v.StoreName()).Scan(&version))
		assert.Equal(t, len(v.Steps()), version, v.StoreName())
	}
}

// TestFixturesSQLite opens the SQLite database of every fixture directory (see
// fixtureDirs) as an upgrade does: it runs the contract steps of the endorse-tx store and the
// vault, opens and migrates every store, and reads back every row.
func TestFixturesSQLite(t *testing.T) {
	t.Parallel()
	for name, dir := range fixtureDirs(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "fsc.sqlite")
			require.NoError(t, os.WriteFile(path, migratetest.ReadFixture(t, dir, "fsc.sqlite"), 0o600))

			db, err := sql.Open("sqlite", "file:"+path)
			require.NoError(t, err)
			var n int
			require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_master WHERE type IN ('trigger', 'view')").Scan(&n))
			require.Zero(t, n, "the fixture must hold no triggers or views: they run SQL when the test opens it")
			require.NoError(t, db.Close())

			cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: "file:" + path}))
			dbp := vsqlite.NewDBProvider()
			rw, err := dbp.Get(t.Context(), vsqlite.Opts{DataSource: "file:" + path})
			require.NoError(t, err)
			runContract(t, rw.WriteDB, migrate.SQLite,
				must(sqlite.NewEndorseTxStore(rw, tableNames(t, "default")))(t),
				must(sqlite.NewVaultStore(rw, tableNames(t, "net", "ch")))(t))
			var s fixtureStores
			s.kvs = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", isqlite.NewKeyValueStore))(t)
			s.bind = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", idsqlite.NewBindingStore, "default"))(t)
			s.sign = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", idsqlite.NewSignerInfoStore, "default"))(t)
			s.aud = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", idsqlite.NewAuditInfoStore, "default"))(t)
			s.etx = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewEndorseTxStore, "default"))(t)
			s.meta = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewMetadataStore, "default"))(t)
			s.env = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewEnvelopeStore, "default"))(t)
			s.vault = must(vsqlite.NewPersistence(t.Context(), cp, dbp, "", sqlite.NewVaultStore, "net", "ch"))(t)
			checkRows(t, s)

			for _, table := range []string{"fsc_kvs", "fsc_net__ch_vstate"} {
				cols, err := isqlite.PrimaryKeyColumns(t.Context(), rw.ReadDB, table)
				require.NoError(t, err)
				assert.Equal(t, "ns,pkey", cols, table)
			}
			requireLatest(t, rw.ReadDB, s)
		})
	}
}

// TestPostgresFixtures restores the Postgres database of every fixture directory (see
// fixtureDirs) and opens it as an upgrade does: it runs the contract steps of the endorse-tx
// store and the vault, opens and migrates every store, and reads back every row.
func TestPostgresFixtures(t *testing.T) {
	t.Parallel()
	for name, dir := range fixtureDirs(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := migratetest.Dump{}
			require.NoError(t, json.Unmarshal(migratetest.ReadFixture(t, dir, "fsc.postgres.json"), &fixture))

			terminate, ds, err := postgrestest.StartPostgres(t.Context(), postgrestest.ConfigFromEnv(), nil)
			require.NoError(t, err)
			t.Cleanup(terminate)
			dbp := vpostgres.NewDBProvider()
			rw, err := dbp.Get(t.Context(), vpostgres.Opts{DataSource: ds})
			require.NoError(t, err)
			migratetest.RestorePostgres(t, rw.WriteDB, fixture)

			cp := vpostgres.NewConfigReader(storagetest.Persistences(vpostgres.Config{DataSource: ds}))
			runContract(t, rw.WriteDB, migrate.Postgres,
				must(postgres.NewEndorseTxStore(rw, tableNames(t, "default")))(t),
				must(postgres.NewVaultStore(rw, tableNames(t, "net", "ch")))(t))
			var s fixtureStores
			s.kvs = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", ipostgres.NewKeyValueStore))(t)
			s.bind = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", idpostgres.NewBindingStore, "default"))(t)
			s.sign = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", idpostgres.NewSignerInfoStore, "default"))(t)
			s.aud = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", idpostgres.NewAuditInfoStore, "default"))(t)
			s.etx = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", postgres.NewEndorseTxStore, "default"))(t)
			s.meta = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", postgres.NewMetadataStore, "default"))(t)
			s.env = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", postgres.NewEnvelopeStore, "default"))(t)
			s.vault = must(vpostgres.NewPersistence(t.Context(), cp, dbp, "", postgres.NewVaultStore, "net", "ch"))(t)
			checkRows(t, s)

			for _, table := range []string{"fsc_kvs", "fsc_net__ch_vstate"} {
				_, cols, err := ipostgres.PrimaryKey(t.Context(), rw.ReadDB, table)
				require.NoError(t, err)
				assert.Equal(t, "ns,pkey", cols, table)
			}
			requireLatest(t, rw.ReadDB, s)
		})
	}
}

// must returns a function that fails t if err is set and returns v otherwise.
func must[V any](v V, err error) func(*testing.T) V {
	return func(t *testing.T) V {
		t.Helper()
		require.NoError(t, err)
		return v
	}
}
