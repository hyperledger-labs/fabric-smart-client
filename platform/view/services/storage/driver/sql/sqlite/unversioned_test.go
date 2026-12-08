/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivertesting "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/testing"
)

func openSQLiteKVS(t *testing.T, dataSource string, skipCreate bool) *KeyValueStore {
	t.Helper()
	store, err := NewPersistenceWithOpts(t.Context(), NewConfigProvider(drivertesting.MockConfig(Config{
		DataSource:      dataSource,
		SkipCreateTable: skipCreate,
	})), NewDbProvider(), "", NewKeyValueStore)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// CreateSchema rebuilds a key-value table whose primary key is (pkey, ns).
// Rows in two namespaces that share keys stay in the namespace they were
// written to, and a second call does nothing.
func TestKVSReordersPrimaryKey(t *testing.T) {
	t.Parallel()

	store := openSQLiteKVS(t, "file:"+filepath.Join(t.TempDir(), "kvs.db"), false)
	ctx := t.Context()
	table := store.table
	_, err := store.writeDB.ExecContext(t.Context(), "DROP TABLE "+table)
	require.NoError(t, err)
	_, err = store.writeDB.ExecContext(t.Context(), `CREATE TABLE `+table+` (
		ns TEXT NOT NULL,
		pkey BYTEA NOT NULL,
		val BYTEA NOT NULL DEFAULT '',
		PRIMARY KEY (pkey, ns)
	)`)
	require.NoError(t, err)
	_, err = store.writeDB.ExecContext(t.Context(), "INSERT INTO "+table+" (ns, pkey, val) VALUES (?, ?, ?), (?, ?, ?), (?, ?, ?)",
		"ns-a", []byte("k2"), []byte("a2"),
		"ns-a", []byte("k1"), []byte("a1"),
		"ns-b", []byte("k1"), []byte("b1"),
	)
	require.NoError(t, err)

	require.NoError(t, store.CreateSchema(t.Context()))
	cols, err := PrimaryKeyColumns(t.Context(), store.readDB, table)
	require.NoError(t, err)
	require.Equal(t, "ns,pkey", cols)
	require.NoError(t, store.CreateSchema(t.Context()))

	got, err := store.GetState(ctx, "ns-b", "k1")
	require.NoError(t, err)
	require.Equal(t, []byte("b1"), got)
	it, err := store.GetStateRangeScanIterator(ctx, "ns-a", "k1", "k3")
	require.NoError(t, err)
	reads, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Equal(t, []string{"k1", "k2"}, []string{reads[0].Key, reads[1].Key})
}

// GetStateRangeScanIterator uses the (ns, pkey) index and does not sort.
func TestKVSRangePlanUsesNamespaceKey(t *testing.T) {
	t.Parallel()

	store := openSQLiteKVS(t, "file:"+filepath.Join(t.TempDir(), "kvs.db"), false)
	ctx := context.Background()
	for _, ns := range []string{"ns-a", "ns-b"} {
		for _, k := range []string{"k1", "k2", "k3"} {
			require.NoError(t, store.SetState(ctx, ns, k, []byte(k)))
		}
	}

	rows, err := store.readDB.QueryContext(ctx, "EXPLAIN QUERY PLAN SELECT pkey, val FROM "+store.table+
		" WHERE (ns = $1 AND (pkey >= $2 AND pkey < $3)) ORDER BY pkey ASC", "ns-a", []byte("k1"), []byte("k3"))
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

// TestKVSRetriesBusyWrite checks a KVS write rejected with SQLITE_BUSY is retried
// rather than failing at once: the write lock is held from another connection, so
// every attempt is busy and the store reports it only after the retries are spent.
func TestKVSRetriesBusyWrite(t *testing.T) {
	t.Parallel()

	store := openSQLiteKVS(t, "file:"+filepath.Join(t.TempDir(), "kvs.db")+"?_pragma=busy_timeout(0)", false)
	retry, ok := store.writeDB.(*retryWriteDB)
	require.True(t, ok, "KVS write DB is %T, want *retryWriteDB", store.writeDB)
	hook := &busyHook{}
	retry.errorWrapper = hook

	locker, err := store.readDB.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = locker.Close() })
	_, err = locker.ExecContext(t.Context(), "BEGIN EXCLUSIVE")
	require.NoError(t, err)

	require.ErrorIs(t, store.SetState(t.Context(), "ns", "k", []byte("v")), driver.SqlBusy)
	require.Equal(t, maxBusyRetries, hook.busy)
}

// Step 1 of the KVS rebuilds a table keyed (pkey, ns) through Migrate and
// keeps every row.
func TestKVSMigratesOldLayout(t *testing.T) {
	t.Parallel()

	ds := "file:" + filepath.Join(t.TempDir(), "kvs.db")
	store := openSQLiteKVS(t, ds, false)
	table := store.table
	for _, stmt := range []string{
		"DROP TABLE " + table,
		"DROP TABLE fsc_schema_versions",
		"CREATE TABLE " + table + " (ns TEXT NOT NULL, pkey BYTEA NOT NULL, val BYTEA NOT NULL DEFAULT '', PRIMARY KEY (pkey, ns))",
	} {
		_, err := store.writeDB.ExecContext(t.Context(), stmt)
		require.NoError(t, err)
	}
	_, err := store.writeDB.ExecContext(t.Context(), "INSERT INTO "+table+" (ns, pkey, val) VALUES (?, ?, ?), (?, ?, ?)",
		"ns-a", []byte("k1"), []byte("a1"), "ns-b", []byte("k1"), []byte("b1"))
	require.NoError(t, err)

	reopened := openSQLiteKVS(t, ds, false)
	cols, err := PrimaryKeyColumns(t.Context(), reopened.readDB, table)
	require.NoError(t, err)
	require.Equal(t, "ns,pkey", cols)
	got, err := reopened.GetState(t.Context(), "ns-b", "k1")
	require.NoError(t, err)
	require.Equal(t, []byte("b1"), got)
}
