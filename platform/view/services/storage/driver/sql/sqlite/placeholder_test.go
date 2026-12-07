/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// recordingWriteDB records the statements run through ExecContext.
type recordingWriteDB struct {
	common.WriteDB
	mu      sync.Mutex
	queries []string
}

func (r *recordingWriteDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	r.mu.Lock()
	r.queries = append(r.queries, query)
	r.mu.Unlock()
	return r.WriteDB.ExecContext(ctx, query, args...)
}

// The SQLite key-value, binding and signer-info stores write ? placeholders, which
// SQLite binds in time linear in their number.
func TestStoresWriteQuestionPlaceholders(t *testing.T) {
	t.Parallel()

	dbs, err := open(Opts{DataSource: tempDataSource(t, "placeholders")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbs.WriteDB.Close(); _ = dbs.ReadDB.Close() })
	tables, err := common.GetTableNames("")
	require.NoError(t, err)
	// Create the tables without recording: the migration steps write $N by hand.
	require.NoError(t, buildKeyValueStore(dbs.ReadDB, dbs.WriteDB, tables.KVS, 0).CreateSchema())
	require.NoError(t, buildBindingStore(dbs.ReadDB, dbs.WriteDB, tables.Binding, 0).CreateSchema())
	require.NoError(t, buildSignerInfoStore(dbs.ReadDB, dbs.WriteDB, tables.SignerInfo, 0).CreateSchema())

	ctx := t.Context()
	for name, write := range map[string]func(common.WriteDB) error{
		"kvs": func(w common.WriteDB) error {
			return buildKeyValueStore(dbs.ReadDB, w, tables.KVS, 0).SetState(ctx, "ns", "k", []byte("v"))
		},
		"binding": func(w common.WriteDB) error {
			return buildBindingStore(dbs.ReadDB, w, tables.Binding, 0).PutBindings(ctx, view.Identity("lt"), view.Identity("eph"))
		},
		"signerinfo": func(w common.WriteDB) error {
			return buildSignerInfoStore(dbs.ReadDB, w, tables.SignerInfo, 0).PutSigner(ctx, view.Identity("signer"))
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
