/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// openTestDB opens a fresh sqlite database under t's temp dir.
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	return db
}

// TestWrapErrorPassesThroughNonSqliteErrors checks an error that is not from sqlite is
// returned unchanged.
func TestWrapErrorPassesThroughNonSqliteErrors(t *testing.T) {
	t.Parallel()

	err := errors.New("not sqlite")

	assert.Equal(t, err, (&ErrorMapper{}).WrapError(err))
}

// TestWrapErrorMapsUniqueViolation checks a duplicate primary key maps to
// driver.UniqueKeyViolation.
func TestWrapErrorMapsUniqueViolation(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	_, err := db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO t (id) VALUES (1)")
	require.NoError(t, err)

	_, err = db.Exec("INSERT INTO t (id) VALUES (1)")
	require.Error(t, err)

	require.ErrorIs(t, (&ErrorMapper{}).WrapError(err), driver.UniqueKeyViolation)
}

// TestWrapErrorLeavesUnmappedCodes checks a sqlite error with no mapping is returned as
// the sqlite error rather than a driver error.
func TestWrapErrorLeavesUnmappedCodes(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	_, err := db.Exec("NOT VALID SQL")
	require.Error(t, err)

	wrapped := (&ErrorMapper{}).WrapError(err)

	var sqliteErr *sqlite.Error
	require.ErrorAs(t, wrapped, &sqliteErr, "still a sqlite error")
	require.NotErrorIs(t, wrapped, driver.UniqueKeyViolation)
	require.NotErrorIs(t, wrapped, driver.SqlBusy)

	// The context a caller added is kept.
	assert.ErrorContains(t, (&ErrorMapper{}).WrapError(errors.Wrap(err, "failed writing state")), "failed writing state")
}

// TestWrapErrorWarnsForUnmappedCodesButSQLiteError checks that an unmapped code
// logs a warning, except SQLITE_ERROR, which never gets a sentinel. It swaps
// the package logger, so it does not run in parallel.
func TestWrapErrorWarnsForUnmappedCodesButSQLiteError(t *testing.T) { //nolint:paralleltest // swaps the package logger
	l, r := loggingtest.NewTestLogger(t)
	old := logger
	logger = l
	t.Cleanup(func() { logger = old })

	db := openTestDB(t)
	_, err := db.Exec("NOT VALID SQL")
	require.Error(t, err)
	require.Equal(t, err, (&ErrorMapper{}).WrapError(err))
	require.Empty(t, r.Messages())

	_, err = db.Exec("CREATE TABLE t (id INTEGER NOT NULL)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO t (id) VALUES (NULL)") // SQLITE_CONSTRAINT_NOTNULL, unmapped
	require.Error(t, err)
	require.Equal(t, err, (&ErrorMapper{}).WrapError(err))
	require.Equal(t, []string{"unmapped sqlite error with code [1299]"}, r.Messages())
}

// TestWrapErrorMapsBusySnapshot checks SQLITE_BUSY_SNAPSHOT (517) maps to
// driver.SqlBusy. A read transaction that tries to write after another connection
// committed gets 517 at once: SQLite does not call the busy handler for it.
func TestWrapErrorMapsBusySnapshot(t *testing.T) {
	t.Parallel()

	dbs, err := open(t.Context(), Opts{DataSource: tempDataSource(t, "snapshot"), MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbs.ReadDB.Close(); _ = dbs.WriteDB.Close() })
	_, err = dbs.WriteDB.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)

	tx, err := dbs.ReadDB.Begin()
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var n int
	require.NoError(t, tx.QueryRow("SELECT COUNT(*) FROM t").Scan(&n))

	_, err = dbs.WriteDB.Exec("INSERT INTO t (id) VALUES (1)")
	require.NoError(t, err)

	_, err = tx.Exec("INSERT INTO t (id) VALUES (2)")
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, err, &sqliteErr)
	require.Equal(t, 517, sqliteErr.Code())

	assert.ErrorIs(t, (&ErrorMapper{}).WrapError(err), driver.SqlBusy)
}

// TestSentinelForFallsBackToPrimaryCode checks an extended code without its own entry
// maps by its primary code, and a constraint failure other than a unique or primary
// key violation does not map to driver.UniqueKeyViolation.
func TestSentinelForFallsBackToPrimaryCode(t *testing.T) {
	t.Parallel()

	for code, want := range map[int]error{
		5:    driver.SqlBusy,            // SQLITE_BUSY
		261:  driver.SqlBusy,            // SQLITE_BUSY_RECOVERY
		517:  driver.SqlBusy,            // SQLITE_BUSY_SNAPSHOT
		773:  driver.SqlBusy,            // SQLITE_BUSY_TIMEOUT
		1555: driver.UniqueKeyViolation, // SQLITE_CONSTRAINT_PRIMARYKEY
		2067: driver.UniqueKeyViolation, // SQLITE_CONSTRAINT_UNIQUE
		19:   nil,                       // SQLITE_CONSTRAINT
		787:  nil,                       // SQLITE_CONSTRAINT_FOREIGNKEY
		1:    nil,                       // SQLITE_ERROR
	} {
		assert.Equal(t, want, sentinelFor(code), "code %d", code)
	}
}

// TestIsCantOpen checks that only a SQLite SQLITE_CANTOPEN error, found anywhere in the
// chain, is reported as one.
func TestIsCantOpen(t *testing.T) {
	t.Parallel()

	assert.False(t, isCantOpen(errors.New("can't open")), "a plain error is not a SQLite error")

	missing := filepath.Join(t.TempDir(), "missing", "test.db")
	db, err := sql.Open("sqlite", "file:"+missing+"?mode=rw")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	err = db.Ping()
	require.Error(t, err)
	assert.True(t, isCantOpen(errors.Wrap(err, "wrapped")), "a wrapped SQLITE_CANTOPEN error is one: %v", err)

	db = openTestDB(t)
	_, err = db.Exec("CREATE TABLE t (k TEXT PRIMARY KEY)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO t VALUES ('a'), ('a')")
	require.Error(t, err)
	assert.False(t, isCantOpen(err), "another SQLite error is not one: %v", err)
}
