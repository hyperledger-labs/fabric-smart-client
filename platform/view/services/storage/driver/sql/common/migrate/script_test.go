/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package migrate_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

// scriptStore returns a store whose steps create a table, add a column, rewrite
// rows in Go, and, as a contract step, drop the column.
func scriptStore(name string) *store {
	return &store{name: name, steps: []migrate.Step{
		{Version: 1, Name: "create", SQL: []string{"CREATE TABLE " + name + " (id INT PRIMARY KEY, v TEXT)"}},
		{Version: 2, Name: "add column", SQL: []string{"ALTER TABLE " + name + " ADD COLUMN w TEXT;", "CREATE INDEX " + name + "_w ON " + name + " (w)"}},
		{Version: 3, Name: "backfill", SQL: []string{"ALTER TABLE " + name + " ADD COLUMN x TEXT"}, Go: func(ctx context.Context, q migrate.Execer) error {
			_, err := q.ExecContext(ctx, "UPDATE "+name+" SET x = v")
			return err
		}},
		{Version: 4, Name: "drop v", SQL: []string{"ALTER TABLE " + name + " DROP COLUMN v"}, Contract: true},
	}}
}

// catalog describes the tables, columns and indexes of the public schema and the
// rows of the versions table, to compare two databases.
func catalog(t *testing.T, db *sql.DB, versions string) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		"SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || coalesce(column_default, '') FROM information_schema.columns WHERE table_schema = 'public' ORDER BY 1",
		"SELECT indexname || ' ' || indexdef FROM pg_indexes WHERE schemaname = 'public' ORDER BY 1",
		"SELECT store || ' ' || version || ' ' || readable_by FROM " + versions + " ORDER BY 1",
	} {
		out = append(out, queryStrings(t, db, q)...)
	}
	return out
}

// queryStrings returns the single text column of the rows of q.
func queryStrings(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), q)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		out = append(out, s)
	}
	require.NoError(t, rows.Err())
	return out
}

func openerRows(t *testing.T, db *sql.DB, openers string) int {
	t.Helper()
	var ok bool
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT to_regclass($1) IS NOT NULL", openers).Scan(&ok))
	if !ok {
		return 0
	}
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+openers).Scan(&n))
	return n
}

func TestPostgresSQLOutput(t *testing.T) {
	t.Parallel()

	// The script of a new database, applied to an empty one, gives the schema and
	// the version rows that Migrate gives, and a check-only open accepts it.
	t.Run("NewDatabase", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		printed, applied, migrated := postgresBackend(t).open(t), postgresBackend(t).open(t), postgresBackend(t).open(t)
		a, b := scriptStore("new_a"), scriptStore("new_b")

		var out strings.Builder
		opt := migrate.WithSQLOutput(&out)
		for _, s := range []*store{a, b, a} { // a again: printed once
			require.ErrorIs(t, migrate.Migrate(ctx, printed, migrate.Postgres, "scr", s, opt), migrate.ErrPending)
		}
		script := out.String()
		require.Equal(t, 1, strings.Count(script, "CREATE TABLE IF NOT EXISTS scr_schema_versions"))
		require.Equal(t, 1, strings.Count(script, "-- store [new_a] step 1 [create]"))
		require.Contains(t, script, "-- store [new_b] step 4 [drop v]\nBEGIN;\nSELECT pg_advisory_xact_lock(")
		require.Contains(t, script, "LOCK TABLE scr_schema_openers IN SHARE ROW EXCLUSIVE MODE;")
		require.Contains(t, script, "ALTER TABLE new_b DROP COLUMN v;\nINSERT INTO scr_schema_versions (store, version, readable_by) VALUES ('new_b', 4, 4)")
		require.Contains(t, script, "ALTER TABLE new_a ADD COLUMN w TEXT;\nCREATE INDEX")
		require.Zero(t, openerRows(t, printed, "scr_schema_openers"), "the script records no opener")
		require.Empty(t, catalogPublic(t, printed), "printing creates nothing")

		_, err := applied.ExecContext(ctx, script)
		require.NoError(t, err)
		for _, s := range []*store{a, b} {
			require.NoError(t, migrate.Migrate(ctx, migrated, migrate.Postgres, "scr", s))
		}
		require.Equal(t, catalog(t, migrated, "scr_schema_versions"), catalog(t, applied, "scr_schema_versions"))
		for _, s := range []*store{a, b} {
			require.NoError(t, migrate.Migrate(ctx, applied, migrate.Postgres, "scr", s, migrate.WithCheckOnly()))
		}
	})

	t.Run("OlderVersion", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "old", newStore("old_s", 1)))
		next := newStore("old_s", 3)

		var out strings.Builder
		err := migrate.Migrate(ctx, db, migrate.Postgres, "old", next, migrate.WithSQLOutput(&out))
		require.ErrorIs(t, err, migrate.ErrPending)
		require.NotContains(t, out.String(), "step 1 ")
		require.Contains(t, out.String(), "-- store [old_s] step 2 [create old_s_t2]")
		require.Contains(t, out.String(), "-- store [old_s] step 3 [create old_s_t3]")

		_, err = db.ExecContext(ctx, out.String())
		require.NoError(t, err)
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "old", next, migrate.WithCheckOnly()))
	})

	t.Run("NothingPending", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		s := newStore("cur_s", 2)
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "cur", s))
		_, err := db.ExecContext(ctx, "DELETE FROM cur_schema_openers")
		require.NoError(t, err)

		var out strings.Builder
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "cur", s, migrate.WithSQLOutput(&out)))
		require.NotContains(t, out.String(), "BEGIN")
		require.Zero(t, openerRows(t, db, "cur_schema_openers"), "the script records no opener")
	})

	// On a store that exists, the script stops before the first pending step with Go.
	t.Run("GoStepOnExistingStore", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		s := scriptStore("go_s")
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "gos", &store{name: s.name, steps: s.steps[:1]}))

		var out strings.Builder
		err := migrate.Migrate(ctx, db, migrate.Postgres, "gos", s, migrate.WithSQLOutput(&out))
		require.ErrorIs(t, err, migrate.ErrGoStep)
		require.NotErrorIs(t, err, migrate.ErrPending)
		require.ErrorContains(t, err, "step 3 [backfill]")
		require.Contains(t, out.String(), "-- store [go_s] step 2 [add column]")
		require.NotContains(t, out.String(), "-- store [go_s] step 3")
		require.Contains(t, out.String(), "stops before step 3 [backfill]")
	})

	// A store without a row whose table exists is not new either.
	t.Run("GoStepOnUnversionedTable", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		_, err := db.ExecContext(ctx, "CREATE TABLE unv_s (id INT PRIMARY KEY, v TEXT)")
		require.NoError(t, err)
		s := scriptStore("unv_s")
		s.steps[0].SQL = []string{"CREATE TABLE IF NOT EXISTS unv_s (id INT PRIMARY KEY, v TEXT)"}

		var out strings.Builder
		require.ErrorIs(t, migrate.Migrate(ctx, db, migrate.Postgres, "unv", s, migrate.WithSQLOutput(&out)), migrate.ErrGoStep)
		require.Contains(t, out.String(), "-- store [unv_s] step 2 [add column]")
	})

	t.Run("Contract", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		s := newStore("con_s", 2)
		s.steps[1].Contract = true
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "con", newStore("con_s", 1), migrate.WithNode("old")))

		var out strings.Builder
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "con", s, migrate.WithSQLOutput(&out)), "without --contract the contract step waits")
		require.NotContains(t, out.String(), "step 2")

		out.Reset()
		err := migrate.Migrate(ctx, db, migrate.Postgres, "con", s, migrate.WithSQLOutput(&out), migrate.WithContract())
		require.ErrorIs(t, err, migrate.ErrOlderOpener)
		require.Empty(t, out.String())

		// A required contract step left out of the script fails as --check does.
		s.steps[1].Required = true
		out.Reset()
		err = migrate.Migrate(ctx, db, migrate.Postgres, "con", s, migrate.WithSQLOutput(&out))
		require.ErrorIs(t, err, migrate.ErrContractPending)
		require.ErrorContains(t, err, "step 2")
		s.steps[1].Required = false

		_, err = db.ExecContext(ctx, "DELETE FROM con_schema_openers")
		require.NoError(t, err)
		require.ErrorIs(t, migrate.Migrate(ctx, db, migrate.Postgres, "con", s, migrate.WithSQLOutput(&out), migrate.WithContract()), migrate.ErrPending)
		require.Contains(t, out.String(), "VALUES ('con_s', 2, 2)")

		// A binary without the contract step that opens the store after printing
		// makes the script fail before the step.
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "con", newStore("con_s", 1), migrate.WithNode("late")))
		_, err = db.ExecContext(ctx, out.String())
		require.ErrorContains(t, err, "store [con_s] is opened by a binary that lacks contract step 2")
		require.Equal(t, []string{"con_s 1 0"}, queryStrings(t, db, "SELECT store || ' ' || version || ' ' || readable_by FROM con_schema_versions"))
	})

	// A script applied after the store moved on fails instead of setting the
	// versions row back.
	t.Run("StaleScript", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		db := postgresBackend(t).open(t)
		s := newStore("stale_s", 3)
		s.steps[2].Contract = true
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "st", newStore("stale_s", 1)))

		var out strings.Builder
		require.ErrorIs(t, migrate.Migrate(ctx, db, migrate.Postgres, "st", s, migrate.WithSQLOutput(&out)), migrate.ErrPending)
		require.Contains(t, out.String(), "-- store [stale_s] step 2 ")
		require.NoError(t, migrate.Migrate(ctx, db, migrate.Postgres, "st", s, migrate.WithContract(), migrate.WithForgetOpeners("")))

		_, err := db.ExecContext(ctx, out.String())
		require.ErrorContains(t, err, "store [stale_s] is not at version 1; print the script again")
		require.Equal(t, []string{"stale_s 3 3"}, queryStrings(t, db, "SELECT store || ' ' || version || ' ' || readable_by FROM st_schema_versions"))
	})
}

// catalogPublic lists the tables of the public schema.
func catalogPublic(t *testing.T, db *sql.DB) []string {
	t.Helper()
	return queryStrings(t, db, "SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' ORDER BY 1")
}

func TestSQLOutputSQLite(t *testing.T) {
	t.Parallel()
	db := sqliteBackend(t).open(t)
	var out strings.Builder
	err := migrate.Migrate(t.Context(), db, migrate.SQLite, "lite", newStore("lite_s", 1), migrate.WithSQLOutput(&out))
	require.ErrorContains(t, err, "Postgres only")
	require.Empty(t, out.String())
}
