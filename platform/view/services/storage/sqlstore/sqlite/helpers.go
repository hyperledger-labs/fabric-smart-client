/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"

	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// IsolationLevels maps the isolation levels SQLite can begin a transaction with.
var IsolationLevels sqlstore.IsolationLevelMapper = isqlite.IsolationLevels

// NewRetryWriteDB wraps the write pool db so busy ExecContext statements are retried.
func NewRetryWriteDB(db *sql.DB) sqlstore.WriteDB {
	return isqlite.NewRetryWriteDB(db)
}

// TableLayout names a table and its columns for a rebuild. Every field is required.
type TableLayout struct {
	// Name is the table's name.
	Name string
	// ColumnDefs declares the staging table's columns, without a primary key, such as
	// "ns TEXT NOT NULL, pkey BYTEA NOT NULL"; the staging table gets PRIMARY KEY (ns, pkey).
	ColumnDefs string
	// CopyColumns is the column list copied, in the same order on both tables, such as
	// "ns, pkey, val".
	CopyColumns string
}

// ReorderPrimaryKey changes the primary key of table from (pkey, ns) to (ns, pkey)
// by rebuilding the table in one transaction. SQLite cannot replace a primary
// key in place.
//
// The order is read once before the transaction, so a table that already has
// (ns, pkey) is left alone, and again after a write lock, so replicas sharing
// the file rebuild it once. Any other column order is an error and the table
// is left unchanged.
//
// The rebuild holds the write lock, so other writers wait for it. A replica
// that waits longer than busy_timeout fails with SQLITE_BUSY and finds the
// table already reordered on its next start. This function does not retry
// that error.
func ReorderPrimaryKey(ctx context.Context, readDB *sql.DB, writeDB sqlstore.WriteDB, table TableLayout) error {
	return isqlite.ReorderPrimaryKey(ctx, readDB, writeDB, table.Name, table.ColumnDefs, table.CopyColumns)
}

// ReorderPrimaryKeyTx is ReorderPrimaryKey inside the caller's transaction q,
// which must already hold the write lock, such as a BEGIN IMMEDIATE
// transaction: it reads the key order and rebuilds a table keyed (pkey, ns).
// Any order other than (ns, pkey) or (pkey, ns) is an error.
func ReorderPrimaryKeyTx(ctx context.Context, q migrate.Execer, table TableLayout) error {
	return isqlite.ReorderPrimaryKeyTx(ctx, q, table.Name, table.ColumnDefs, table.CopyColumns)
}

// PrimaryKeyColumns returns table's primary-key columns in index order, joined
// by commas. The table name is bound, so a connection that rejects
// double-quoted string literals still works.
func PrimaryKeyColumns(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, table string,
) (string, error) {
	return isqlite.PrimaryKeyColumns(ctx, q, table)
}
