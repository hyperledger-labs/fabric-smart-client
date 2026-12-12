/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package schema_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	vpostgres "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// releaseDirRe matches the name of a release's fixture directory under testdata.
var releaseDirRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// fixtureVersions returns the releases with a fixture directory in dir: the releases
// whose databases HEAD must open and migrate. testdata/README.md describes how they are
// generated.
func fixtureVersions(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var versions []string
	for _, e := range entries {
		if e.IsDir() && releaseDirRe.MatchString(e.Name()) {
			versions = append(versions, e.Name())
		}
	}
	return versions
}

func TestFixtureVersionsFromTestdata(t *testing.T) {
	t.Parallel()
	require.Subset(t, fixtureVersions(t, "testdata"), []string{"v0.26.0", "v0.27.0", "v0.28.0"})

	dir := t.TempDir()
	for _, d := range []string{"v0.27.0", "v0.100.0", "v9.9.9", "steps", "v1.0"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, d), 0o750))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "v1.0.0"), nil, 0o600))
	require.ElementsMatch(t, []string{"v0.27.0", "v0.100.0", "v9.9.9"}, fixtureVersions(t, dir))
}

// fixtureDirEnv names an extra fixture directory, written by testdata/generate.sh
// outside the repository, that the fixture tests open as well. The fixtures
// workflow sets it to a fresh fixture of the latest release, so that a
// generate.go that no longer builds against a release fails CI.
const fixtureDirEnv = "FSC_FIXTURE_DIR"

// fixtureDirs returns the fixture directories the fixture tests open, keyed by
// subtest name: testdata/<version> for each of fixtureVersions, and the
// directory in fixtureDirEnv if set.
func fixtureDirs(t *testing.T) map[string]string {
	t.Helper()
	dirs := map[string]string{}
	for _, v := range fixtureVersions(t, "testdata") {
		dirs[v] = filepath.Join("testdata", v)
	}
	if dir := os.Getenv(fixtureDirEnv); dir != "" {
		dirs[fixtureDirEnv] = dir
	}
	return dirs
}

// vaultKeys are the keys testdata/generate.go writes to the vault.
var vaultKeys = []vstore.PKey{"plain", "\x00Token\x00alice\x00", "end" + string(utf8.MaxRune)}

// readFixture returns the content of file in the fixture directory dir, after
// checking it against the directory's SHA256SUMS.
func readFixture(t *testing.T, dir, file string) []byte {
	t.Helper()
	sums, err := os.Open(filepath.Join(dir, "SHA256SUMS"))
	require.NoError(t, err)
	defer func() { _ = sums.Close() }()
	want := map[string]string{}
	for s := bufio.NewScanner(sums); s.Scan(); {
		sum, name, ok := strings.Cut(s.Text(), "  ")
		require.True(t, ok, "malformed SHA256SUMS line [%s]", s.Text())
		want[name] = sum
	}
	raw, err := os.ReadFile(filepath.Join(dir, file))
	require.NoError(t, err)
	got := sha256.Sum256(raw)
	require.Equal(t, want[file], hex.EncodeToString(got[:]), "%s/%s does not match SHA256SUMS; regenerate it with testdata/generate.sh", dir, file)
	return raw
}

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
		GetEndorseTx(context.Context, string) ([]byte, error)
	}
	meta interface {
		GetMetadata(context.Context, string) ([]byte, error)
	}
	env interface {
		GetEnvelope(context.Context, string) ([]byte, error)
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
	for key, get := range map[string]func(context.Context, string) ([]byte, error){"etx": s.etx.GetEndorseTx, "meta": s.meta.GetMetadata, "env": s.env.GetEnvelope} {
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
			require.NoError(t, os.WriteFile(path, readFixture(t, dir, "fsc.sqlite"), 0o600))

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

// pgTable mirrors the layout and rows testdata/generate.go records per table.
type pgTable struct {
	Columns []struct {
		Name    string  `json:"name"`
		Type    string  `json:"type"`
		NotNull bool    `json:"notNull"`
		Default *string `json:"default"`
	} `json:"columns"`
	Constraints []string    `json:"constraints"`
	Indexes     []string    `json:"indexes"`
	Rows        [][]*string `json:"rows"`
}

// restorePostgres creates the tables of fixture in db with their columns,
// constraints and indexes, and inserts their rows.
func restorePostgres(t *testing.T, db *sql.DB, fixture map[string]*pgTable) {
	t.Helper()
	ctx := t.Context()
	names := make([]string, 0, len(fixture))
	for name := range fixture {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		table := fixture[name]
		defs := make([]string, 0, len(table.Columns)+len(table.Constraints))
		for _, c := range table.Columns {
			def := c.Name + " " + c.Type
			if seq, ok := sequenceOf(c.Default); ok {
				_, err := db.ExecContext(ctx, "CREATE SEQUENCE "+seq)
				require.NoError(t, err, seq)
			}
			if c.Default != nil {
				def += " DEFAULT " + *c.Default
			}
			if c.NotNull {
				def += " NOT NULL"
			}
			defs = append(defs, def)
		}
		defs = append(defs, table.Constraints...)
		_, err := db.ExecContext(ctx, "CREATE TABLE "+name+" ("+strings.Join(defs, ", ")+")")
		require.NoError(t, err, name)
		for _, idx := range table.Indexes {
			_, err := db.ExecContext(ctx, idx)
			require.NoError(t, err, idx)
		}
		for _, row := range table.Rows {
			cols := make([]string, len(row))
			vals := make([]string, len(row))
			args := make([]any, 0, len(row))
			for i, v := range row {
				c := table.Columns[i]
				cols[i] = c.Name
				if v == nil {
					vals[i] = "NULL"
					continue
				}
				args = append(args, *v)
				p := "$" + strconv.Itoa(len(args))
				if strings.HasPrefix(c.Type, "bytea") {
					vals[i] = "decode(" + p + ", 'hex')"
				} else {
					vals[i] = "convert_from(decode(" + p + ", 'hex'), 'UTF8')::" + c.Type
				}
			}
			_, err := db.ExecContext(ctx, "INSERT INTO "+name+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(vals, ", ")+")", args...) //nolint:gosec // names come from the checked fixture
			require.NoError(t, err, name)
		}
	}
	// SERIAL columns keep counting after the restored rows.
	for _, name := range names {
		for _, c := range fixture[name].Columns {
			if c.Default != nil && strings.HasPrefix(*c.Default, "nextval(") {
				_, err := db.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence($1, $2), coalesce(max("+c.Name+"), 1)) FROM "+name, name, c.Name) //nolint:gosec // names come from the checked fixture
				require.NoError(t, err)
			}
		}
	}
}

// sequenceOf returns the sequence a nextval('seq'::regclass) default reads.
func sequenceOf(def *string) (string, bool) {
	if def == nil {
		return "", false
	}
	seq, ok := strings.CutPrefix(*def, "nextval('")
	if !ok {
		return "", false
	}
	seq, _, ok = strings.Cut(seq, "'")
	return seq, ok
}

// TestPostgresFixtures restores the Postgres database of every fixture directory (see
// fixtureDirs) and opens it as an upgrade does: it runs the contract steps of the endorse-tx
// store and the vault, opens and migrates every store, and reads back every row.
func TestPostgresFixtures(t *testing.T) {
	t.Parallel()
	for name, dir := range fixtureDirs(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := map[string]*pgTable{}
			require.NoError(t, json.Unmarshal(readFixture(t, dir, "fsc.postgres.json"), &fixture))

			terminate, ds, err := postgrestest.StartPostgres(t.Context(), postgrestest.ConfigFromEnv(), nil)
			require.NoError(t, err)
			t.Cleanup(terminate)
			dbp := vpostgres.NewDBProvider()
			rw, err := dbp.Get(t.Context(), vpostgres.Opts{DataSource: ds})
			require.NoError(t, err)
			restorePostgres(t, rw.WriteDB, fixture)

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
