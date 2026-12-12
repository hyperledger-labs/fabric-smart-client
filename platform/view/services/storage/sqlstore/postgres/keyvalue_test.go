/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

func openPostgresKVS(t *testing.T, pgConnStr string) *ipostgres.KeyValueStore {
	t.Helper()
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: pgConnStr}))
	store, err := NewPersistence(t.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// CreateSchema reorders a key-value table whose primary key is (pkey, ns).
// Rows in two namespaces that share keys stay in the namespace they were
// written to, and a second call does nothing.
func TestPostgresKVSReordersPrimaryKey(t *testing.T) {
	t.Parallel()

	dbs, err := NewDBProvider().Get(t.Context(), Opts{DataSource: setupDB(t), MaxOpenConns: 2})
	require.NoError(t, err)
	store, err := ipostgres.NewKeyValueStore(dbs, func(string) (string, error) { return "fsc_kvs", nil })
	require.NoError(t, err)
	ctx := t.Context()
	table := store.Table()
	_, err = store.WriteDB().ExecContext(t.Context(), `CREATE TABLE `+table+` (
		ns TEXT NOT NULL,
		pkey BYTEA NOT NULL,
		val BYTEA NOT NULL DEFAULT '',
		CONSTRAINT kvs_old_pk PRIMARY KEY (pkey, ns)
	)`)
	require.NoError(t, err)
	_, err = store.WriteDB().ExecContext(t.Context(), "INSERT INTO "+table+" (ns, pkey, val) VALUES ($1, $2, $3), ($4, $5, $6), ($7, $8, $9)",
		"ns-a", []byte("k2"), []byte("a2"),
		"ns-a", []byte("k1"), []byte("a1"),
		"ns-b", []byte("k1"), []byte("b1"),
	)
	require.NoError(t, err)

	require.NoError(t, store.CreateSchema(t.Context()))
	_, cols, err := ipostgres.PrimaryKey(t.Context(), store.ReadDB(), table)
	require.NoError(t, err)
	require.Equal(t, "ns,pkey", cols)
	var left int
	require.NoError(t, store.ReadDB().QueryRow("SELECT count(*) FROM pg_constraint WHERE conname = 'kvs_old_pk'").Scan(&left))
	require.Zero(t, left)
	require.NoError(t, store.CreateSchema(t.Context()))

	got, err := store.GetState(ctx, "ns-b", "k1")
	require.NoError(t, err)
	require.Equal(t, []byte("b1"), got)
	it, err := store.GetStateRangeScanIterator(ctx, "ns-a", driver.KeyRange{Start: "k1", End: "k3"})
	require.NoError(t, err)
	reads, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Equal(t, []string{"k1", "k2"}, []string{reads[0].Key, reads[1].Key})
}

// GetStateRangeScanIterator scans the (ns, pkey) index from the namespace and
// does not sort.
func TestPostgresKVSRangePlanUsesNamespaceKey(t *testing.T) {
	t.Parallel()

	store := openPostgresKVS(t, setupDB(t))
	ctx := t.Context()
	for _, ns := range []string{"ns-a", "ns-b"} {
		for _, k := range []string{"k1", "k2", "k3"} {
			require.NoError(t, store.SetState(ctx, ns, k, []byte(k)))
		}
	}

	tx, err := store.WriteDB().BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	_, err = tx.Exec("SET LOCAL enable_seqscan = off")
	require.NoError(t, err)
	_, err = tx.Exec("SET LOCAL enable_bitmapscan = off")
	require.NoError(t, err)
	rows, err := tx.Query("EXPLAIN SELECT pkey, val FROM "+store.Table()+
		" WHERE (ns = $1 AND (pkey >= $2 AND pkey < $3)) ORDER BY pkey ASC", "ns-a", []byte("k1"), []byte("k3"))
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	require.NoError(t, rows.Err())
	require.Contains(t, plan.String(), "Index Cond: ((ns = ")
	require.NotContains(t, plan.String(), "Sort")
}
