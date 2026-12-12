/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"

	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// IsolationLevels maps the isolation levels the pgx driver can begin a transaction
// with. Postgres has no WRITE COMMITTED or LINEARIZABLE level and pgx rejects both,
// so Map rejects LevelWriteCommitted and LevelLinearizable before a transaction is
// opened. pgx runs LevelSnapshot as REPEATABLE READ.
var IsolationLevels sqlstore.IsolationLevelMapper = ipostgres.IsolationLevels

// ReorderPrimaryKey changes table's primary key from (pkey, ns) to (ns, pkey).
// Every query that uses this key filters on one namespace, and (ns, pkey) lets
// that scan start at the namespace. The order is read once without a lock, so a
// table that already has (ns, pkey) never blocks, and again under ACCESS
// EXCLUSIVE, so replicas sharing the database reorder the table once. The
// constraint name comes from pg_constraint, because the table name is
// configurable. Any other column order is an error and the table is left
// unchanged.
func ReorderPrimaryKey(ctx context.Context, writeDB *sql.DB, table string) error {
	return ipostgres.ReorderPrimaryKey(ctx, writeDB, table)
}

// ReorderPrimaryKeyTx is ReorderPrimaryKey inside the caller's transaction q.
// It reads the key order without a lock, so a table keyed (ns, pkey) is never
// locked; otherwise it locks table in ACCESS EXCLUSIVE mode until q ends, reads
// the order again and replaces a (pkey, ns) key, so a node running
// ReorderPrimaryKey on the same table at the same time waits and then finds the
// key reordered. Any order other than (ns, pkey) or (pkey, ns) is an error.
func ReorderPrimaryKeyTx(ctx context.Context, q migrate.Execer, table string) error {
	return ipostgres.ReorderPrimaryKeyTx(ctx, q, table)
}

// PrimaryKey returns table's primary-key constraint name, quoted for use in
// DDL, and its columns in key order, joined by commas.
func PrimaryKey(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, table string,
) (constraint, cols string, err error) {
	return ipostgres.PrimaryKey(ctx, q, table)
}
