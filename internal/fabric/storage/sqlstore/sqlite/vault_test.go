/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlstoretest"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// GetStateRange returns keys sorted in byte order even when SQLite returns
// unordered rows in reverse, which reverse_unordered_selects forces on every
// pooled connection.
func TestVaultStoreRangeIsSorted(t *testing.T) {
	t.Parallel()

	store := openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db")+"?_pragma=reverse_unordered_selects(1)", false)
	ctx := t.Context()
	// One Store per key, in key order, so rowid and index order agree and the
	// reversed scan is unsorted whichever the planner picks.
	for _, k := range []vstore.PKey{"k1", "k111", "k2", "k3"} {
		require.NoError(t, store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{"ns": {k: {Raw: []byte(k), Version: []byte("v")}}}}))
	}

	it, err := store.GetStateRange(ctx, "ns", vstore.KeyRange{Start: "k1", End: "k3"})
	require.NoError(t, err)
	require.Equal(t, []vstore.PKey{"k1", "k111", "k2"}, rangeKeys(t, it))
}

// Store commits a transaction with more writes than SQLite binds parameters in
// one statement.
func TestVaultStoreManyWrites(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultStoreManyWrites(t, openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db"), false))
}

// Store keeps the column a transaction does not write.
func TestVaultStoreKeepsUnwrittenColumn(t *testing.T) {
	t.Parallel()
	sqlstoretest.TestVaultStoreKeepsUnwrittenColumn(t, openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db"), false))
}

// The SQLite vault writes ? placeholders, which SQLite binds in time linear in
// their number; with $N a large transaction commits several times slower.
func TestVaultStoreWritesQuestionPlaceholders(t *testing.T) {
	t.Parallel()
	store := openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db"), false)
	query, _, err := store.SetStatusesBusy([]driver.TxID{"tx1", "tx2"})
	require.NoError(t, err)
	require.Contains(t, query, "VALUES (?,?),(?,?)")
}

func openSQLiteVault(tb testing.TB, dataSource string, skipCreate bool) *VaultStore {
	tb.Helper()
	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{
		DataSource:      dataSource,
		SkipCreateTable: skipCreate,
	}))
	store, err := vsqlite.NewPersistence(tb.Context(), cp, vsqlite.NewDBProvider(), "", NewVaultStore)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = store.Close() })
	return store
}

// recreateStateTable replaces the store's state table with one declaring
// primaryKey, so tests can start from a layout CreateSchema no longer creates.
func recreateStateTable(t *testing.T, store *VaultStore, primaryKey string) {
	t.Helper()
	table := store.tables.StateTable
	_, err := store.writeDB.ExecContext(t.Context(), "DROP TABLE "+table)
	require.NoError(t, err)
	_, err = store.writeDB.ExecContext(t.Context(), `CREATE TABLE `+table+` (
		ns TEXT NOT NULL,
		pkey TEXT NOT NULL,
		val BYTEA DEFAULT '',
		kversion BYTEA DEFAULT '',
		metadata BYTEA DEFAULT '',
		`+primaryKey+`
	)`)
	require.NoError(t, err)
}

func rangeKeys(t *testing.T, it iterators.Iterator[*driver.VaultRead]) []vstore.PKey {
	t.Helper()
	reads, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	keys := make([]vstore.PKey, len(reads))
	for i, r := range reads {
		keys[i] = r.Key
	}
	return keys
}

func requireSQLitePrimaryKey(t *testing.T, store *VaultStore, want string) {
	t.Helper()
	got, err := isqlite.PrimaryKeyColumns(t.Context(), store.readDB, store.tables.StateTable)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func requireState(t *testing.T, store *VaultStore, ns vstore.Namespace, key vstore.PKey, want string) {
	t.Helper()
	read, err := store.GetState(t.Context(), ns, key)
	require.NoError(t, err)
	require.NotNil(t, read)
	require.Equal(t, vstore.RawValue(want), read.Raw)
}

// CreateSchema rebuilds a table whose primary key is (pkey, ns). Rows in two
// namespaces that share keys stay in the namespace they were written to, and a
// second call does nothing.
func TestVaultStoreReordersPrimaryKey(t *testing.T) {
	t.Parallel()

	store := openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db"), false)
	ctx := t.Context()
	recreateStateTable(t, store, "PRIMARY KEY (pkey, ns)")
	require.NoError(t, store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{
		"ns-a": {
			"k2":                 {Raw: []byte("a2"), Version: []byte("v")},
			"k1":                 {Raw: []byte("a1"), Version: []byte("v")},
			"\x00Token\x00alice": {Raw: []byte("tok"), Version: []byte("v")},
		},
		"ns-b": {
			"k1": {Raw: []byte("b1"), Version: []byte("v")},
			"k2": {Raw: []byte("b2"), Version: []byte("v")},
		},
	}}))

	require.NoError(t, store.CreateSchema(t.Context()))
	requireSQLitePrimaryKey(t, store, "ns,pkey")
	require.NoError(t, store.CreateSchema(t.Context()))

	requireState(t, store, "ns-a", "\x00Token\x00alice", "tok")
	requireState(t, store, "ns-b", "k1", "b1")
	it, err := store.GetStateRange(ctx, "ns-a", vstore.KeyRange{Start: "k1", End: "k3"})
	require.NoError(t, err)
	require.Equal(t, []vstore.PKey{"k1", "k2"}, rangeKeys(t, it))
}

// GetStateRange uses the (ns, pkey) index and does not sort.
func TestVaultStoreRangePlanUsesNamespaceKey(t *testing.T) {
	t.Parallel()

	store := openSQLiteVault(t, "file:"+filepath.Join(t.TempDir(), "vault.db"), false)
	ctx := t.Context()
	for _, ns := range []string{"ns-a", "ns-b"} {
		for _, k := range []string{"k1", "k2", "k3"} {
			require.NoError(t, store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{
				ns: {k: {Raw: []byte(k), Version: []byte("v")}},
			}}))
		}
	}

	rows, err := store.readDB.QueryContext(ctx, "EXPLAIN QUERY PLAN SELECT pkey, kversion, val FROM "+store.tables.StateTable+
		" WHERE (ns = $1 AND (pkey >= $2 AND pkey < $3)) ORDER BY pkey ASC", "ns-a", "k1", "k3")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var plan string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		plan += detail + "\n"
	}
	require.NoError(t, rows.Err())
	require.Contains(t, plan, "ns=")
	require.NotContains(t, plan, "USE TEMP B-TREE FOR ORDER BY")
	require.NotContains(t, plan, "SCAN")
}

// Step 1 of the vault rebuilds a state table keyed (pkey, ns) inside the
// migration's BEGIN IMMEDIATE transaction, keeps every row and records version 1;
// the open then fails, as the required contract step waits for node migrate
// --contract.
func TestVaultStoreMigratesOldLayout(t *testing.T) {
	t.Parallel()

	ds := "file:" + filepath.Join(t.TempDir(), "vault.db")
	store := openSQLiteVault(t, ds, false)
	ctx := t.Context()
	recreateStateTable(t, store, "PRIMARY KEY (pkey, ns)")
	require.NoError(t, store.Store(ctx, fstore.TxWrites{Writes: fstore.VaultWrites{
		"ns-a": {"k1": {Raw: []byte("a1"), Version: []byte("v")}},
		"ns-b": {"k1": {Raw: []byte("b1"), Version: []byte("v")}},
	}}))
	_, err := store.writeDB.ExecContext(ctx, "DROP TABLE fsc_schema_versions")
	require.NoError(t, err)

	cp := vsqlite.NewConfigReader(storagetest.Persistences(vsqlite.Config{DataSource: ds}))
	_, err = vsqlite.NewPersistence(t.Context(), cp, vsqlite.NewDBProvider(), "", NewVaultStore)
	require.ErrorIs(t, err, migrate.ErrPending)
	requireSQLitePrimaryKey(t, store, "ns,pkey")
	requireState(t, store, "ns-a", "k1", "a1")
	requireState(t, store, "ns-b", "k1", "b1")
	var version int
	require.NoError(t, store.readDB.QueryRowContext(ctx, "SELECT version FROM fsc_schema_versions WHERE store = $1", store.StoreName()).Scan(&version))
	require.Equal(t, 1, version, "the contract step waits for node migrate --contract")
}
