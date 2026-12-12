/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// recordingWriteDB records the statements run through ExecContext.
type recordingWriteDB struct {
	sqlstore.WriteDB
	queries []string
}

func (r *recordingWriteDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	r.queries = append(r.queries, query)
	return r.WriteDB.ExecContext(ctx, query, args...)
}

// The SQLite key-value store writes ? placeholders, which
// SQLite binds in time linear in their number.
func TestStoresWriteQuestionPlaceholders(t *testing.T) {
	t.Parallel()

	dbs := openRWDB(t, tempDataSource(t, "placeholders"), 0)
	// Create the tables without recording: the migration steps write $N by hand.
	require.NoError(t, buildKeyValueStore(dbs.ReadDB, dbs.WriteDB, "fsc_kvs", 0).CreateSchema(t.Context()))

	ctx := t.Context()
	for name, write := range map[string]func(sqlstore.WriteDB) error{
		"kvs": func(w sqlstore.WriteDB) error {
			return buildKeyValueStore(dbs.ReadDB, w, "fsc_kvs", 0).SetState(ctx, "ns", "k", []byte("v"))
		},
	} {
		rec := &recordingWriteDB{WriteDB: dbs.WriteDB}
		require.NoError(t, write(rec), name)
		require.NotEmpty(t, rec.queries, name)
		for _, q := range rec.queries {
			require.Contains(t, q, "?", name)
			require.NotContains(t, q, "$", name)
		}
	}
}
