/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package migratetest

import (
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
)

func openDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestPostgresDumpRestoreRoundTrip dumps a database with a serial key, a constraint, an
// index, a foreign key to a table that sorts after its own, a trigger that writes to
// another table, and a constraint trigger, restores the dump into an empty database, and checks that the restored
// database dumps to the same content. It also checks that the trigger did not run on the
// restored rows, and that a serial key carries on after the restored rows, or starts at 1
// in an empty table.
func TestPostgresDumpRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	src := openDB(t, postgrestest.NewTestDB(t))
	_, err := src.ExecContext(ctx, `
		CREATE TABLE items (
			id SERIAL,
			name TEXT NOT NULL DEFAULT 'none',
			body BYTEA,
			PRIMARY KEY (id),
			CONSTRAINT items_name_unique UNIQUE (name)
		);
		CREATE INDEX items_body_idx ON items (body);
		CREATE TABLE audit (ref INT NOT NULL REFERENCES items (id), note TEXT);
		CREATE TABLE empty (id SERIAL PRIMARY KEY);
		CREATE FUNCTION noop() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
		CREATE CONSTRAINT TRIGGER empty_check AFTER INSERT ON empty DEFERRABLE FOR EACH ROW EXECUTE FUNCTION noop();
		CREATE FUNCTION log_item() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO audit (ref, note) VALUES (NEW.id, 'inserted ' || NEW.name);
			RETURN NEW;
		END
		$$;
		CREATE TRIGGER items_audit AFTER INSERT ON items FOR EACH ROW EXECUTE FUNCTION log_item();
		INSERT INTO items (name, body) VALUES ('a', '\x00ff'), ('b', NULL);`)
	require.NoError(t, err)

	dump, err := DumpPostgres(ctx, src)
	require.NoError(t, err)
	require.Len(t, dump["items"].Indexes, 1)
	require.Len(t, dump["items"].Functions, 1)
	require.Len(t, dump["items"].Triggers, 1)
	require.Empty(t, dump["audit"].Functions)
	require.Empty(t, dump["audit"].Triggers)
	require.Len(t, dump["empty"].Triggers, 1, "a constraint trigger is a trigger, not a constraint")

	dst := openDB(t, postgrestest.NewTestDB(t))
	RestorePostgres(t, dst, dump)

	restored, err := DumpPostgres(ctx, dst)
	require.NoError(t, err)
	require.Equal(t, dump, restored)

	var audit int
	require.NoError(t, dst.QueryRowContext(ctx, "SELECT count(*) FROM audit").Scan(&audit))
	require.Equal(t, 2, audit, "the trigger must not run on the restored rows")

	_, err = dst.ExecContext(ctx, "INSERT INTO items (name) VALUES ('c')")
	require.NoError(t, err)
	var id int
	require.NoError(t, dst.QueryRowContext(ctx, "SELECT id FROM items WHERE name = 'c'").Scan(&id))
	require.Equal(t, 3, id, "the serial key must carry on after the restored rows")
	require.NoError(t, dst.QueryRowContext(ctx, "SELECT count(*) FROM audit").Scan(&audit))
	require.Equal(t, 3, audit, "the restored trigger must run on new rows")

	require.NoError(t, dst.QueryRowContext(ctx, "INSERT INTO empty DEFAULT VALUES RETURNING id").Scan(&id))
	require.Equal(t, 1, id, "the serial key of an empty table must start at 1")
}
