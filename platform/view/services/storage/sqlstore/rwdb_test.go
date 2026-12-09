/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestClose(t *testing.T) {
	t.Parallel()

	t.Run("closes same DB once", func(t *testing.T) {
		t.Parallel()
		db, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)

		require.NoError(t, Close(db, db))
		require.Error(t, db.Ping())
	})

	t.Run("closes different DBs", func(t *testing.T) {
		t.Parallel()
		readDB, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)
		writeDB, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)

		require.NoError(t, Close(readDB, writeDB))
		require.Error(t, readDB.Ping())
		require.Error(t, writeDB.Ping())
	})
}

func TestRWDB(t *testing.T) {
	t.Parallel()

	t.Run("same DB", func(t *testing.T) {
		t.Parallel()
		db, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, db.Close())
		})

		rwdb := &RWDB{ReadDB: db, WriteDB: db}
		require.Same(t, rwdb.ReadDB, rwdb.WriteDB)
	})

	t.Run("different DBs", func(t *testing.T) {
		t.Parallel()
		readDB, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, readDB.Close())
		})
		writeDB, err := sql.Open("sqlite", ":memory:")
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, writeDB.Close())
		})

		rwdb := &RWDB{ReadDB: readDB, WriteDB: writeDB}
		require.NotSame(t, rwdb.ReadDB, rwdb.WriteDB)
	})
}
