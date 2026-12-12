/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// The public helpers reach the SQLite implementations the stores use.
func TestHelpers(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "h.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	w := sqlite.NewRetryWriteDB(db)
	_, err = w.ExecContext(t.Context(), "CREATE TABLE kv (pkey TEXT, ns TEXT, val BLOB, PRIMARY KEY (pkey, ns))")
	require.NoError(t, err)

	cols, err := sqlite.PrimaryKeyColumns(t.Context(), db, "kv")
	require.NoError(t, err)
	require.Equal(t, "pkey,ns", cols)

	require.NoError(t, sqlite.ReorderPrimaryKey(t.Context(), db, w, sqlite.TableLayout{
		Name:        "kv",
		ColumnDefs:  "ns TEXT, pkey TEXT, val BLOB",
		CopyColumns: "ns, pkey, val",
	}))
	cols, err = sqlite.PrimaryKeyColumns(t.Context(), db, "kv")
	require.NoError(t, err)
	require.Equal(t, "ns,pkey", cols)

	level, err := sqlite.IsolationLevels.Map(driver.LevelDefault)
	require.NoError(t, err)
	require.Equal(t, sql.LevelDefault, level)
}
