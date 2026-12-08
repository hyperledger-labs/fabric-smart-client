/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	fabricpg "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	viewpg "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres/postgrestest"
)

func TestMain(m *testing.M) { os.Exit(postgrestest.RunTests(m)) }

// TestPostgresGoStepsNoOpOnNewStore checks that on a new store the Go part of every registered
// Postgres step changes neither the schema nor the data, so the step's SQL is the whole step
// and node migrate --sql can print it.
func TestPostgresGoStepsNoOpOnNewStore(t *testing.T) {
	t.Parallel()
	total := 0
	for _, s := range migrate.Schemas() {
		if s.Dialect != migrate.Postgres {
			continue
		}
		n, err := runGoStepsOnNewStore(t, s)
		require.NoError(t, err, "store [%s]", s.Store)
		total += n
	}
	t.Logf("ran the Go part of %d Postgres step(s)", total)
	require.Positive(t, total, "no registered Postgres step has a Go part")
}

// TestPostgresGoStepsNoOpOnNewStoreDetectsChange checks that runGoStepsOnNewStore reports a Go
// part that writes a row.
func TestPostgresGoStepsNoOpOnNewStoreDetectsChange(t *testing.T) {
	t.Parallel()
	s := migrate.Schema{Store: "fake", Dialect: migrate.Postgres, Steps: []migrate.Step{{
		Version: 1,
		Name:    "create",
		SQL:     []string{"CREATE TABLE fake (k TEXT PRIMARY KEY)"},
		Go: func(ctx context.Context, q migrate.Execer) error {
			_, err := q.ExecContext(ctx, "INSERT INTO fake VALUES ('x')")
			return err
		},
	}}}
	_, err := runGoStepsOnNewStore(t, s)
	require.ErrorContains(t, err, "step 1")
}

// runGoStepsOnNewStore applies the steps of s in order on a new database, each in one
// transaction like migrate does, and returns how many steps have a Go part. It returns an error
// when a Go part changes the snapshot of the database.
func runGoStepsOnNewStore(t *testing.T, s migrate.Schema) (int, error) {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("pgx", postgrestest.NewTestDB(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	n := 0
	for _, step := range s.Steps {
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		for _, stmt := range step.SQL {
			_, err := tx.ExecContext(ctx, stmt)
			require.NoError(t, err, "step %d", step.Version)
		}
		if step.Go != nil {
			n++
			before := snapshot(t, tx)
			require.NoError(t, step.Go(ctx, tx), "step %d", step.Version)
			if after := snapshot(t, tx); after != before {
				_ = tx.Rollback()
				return n, errors.Errorf("Go of step %d [%s] changed the new store:\nbefore:\n%s\nafter:\n%s", step.Version, step.Name, before, after)
			}
		}
		require.NoError(t, tx.Commit())
	}
	return n, nil
}

// TestPostgresSQLScriptMatchesMigrate checks that the script WithSQLOutput prints for a new
// database holding every registered Postgres store gives the database that Migrate gives.
func TestPostgresSQLScriptMatchesMigrate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	names := postgresStoreNames(t)
	var stores []migrate.Versioned
	for _, s := range migrate.Schemas() {
		if s.Dialect != migrate.Postgres {
			continue
		}
		name, ok := names[s.Store]
		require.True(t, ok, "no store name for schema [%s]: add its constructor to postgresStoreNames", s.Store)
		stores = append(stores, versioned{name: name, steps: s.Steps})
	}
	require.NotEmpty(t, stores)

	open := func() *sql.DB {
		db, err := sql.Open("pgx", postgrestest.NewTestDB(t))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	printed, applied, migrated := open(), open(), open()

	empty := snapshot(t, printed)
	var out strings.Builder
	opt := migrate.WithSQLOutput(&out)
	for _, v := range stores {
		err := migrate.Migrate(ctx, printed, migrate.Postgres, "", v, opt)
		require.ErrorIs(t, err, migrate.ErrPending, "store [%s]", v.StoreName())
		require.NotErrorIs(t, err, migrate.ErrGoStep, "store [%s]", v.StoreName())
	}
	require.Equal(t, empty, snapshot(t, printed), "printing the script changed the database")

	_, err := applied.ExecContext(ctx, out.String())
	require.NoError(t, err, out.String())
	for _, v := range stores {
		require.NoError(t, migrate.Migrate(ctx, migrated, migrate.Postgres, "", v), "store [%s]", v.StoreName())
	}
	want := snapshot(t, migrated)
	require.Regexp(t, `(?m)^column \w*_schema_openers\.`, want, "the openers table is part of the comparison")
	require.Equal(t, len(stores), strings.Count(want, "_schema_versions ("), "each store has a version row:\n%s", want)
	require.Equal(t, want, snapshot(t, applied))
	for _, v := range stores {
		require.NoError(t, migrate.Migrate(ctx, applied, migrate.Postgres, "", v, migrate.WithCheckOnly()), "store [%s]", v.StoreName())
	}
}

// postgresStoreNames returns the primary table name of each Postgres store, built as the
// schema lists build them.
func postgresStoreNames(t *testing.T) map[string]string {
	t.Helper()
	table, err := sqlcommon.NewTableName("")
	require.NoError(t, err)
	dbs := &drivercommon.RWDB{}
	names := map[string]string{}
	for store, newStore := range map[string]func() (migrate.Versioned, error){
		"kvs":        func() (migrate.Versioned, error) { return viewpg.NewKeyValueStore(dbs, table) },
		"binding":    func() (migrate.Versioned, error) { return viewpg.NewBindingStore(dbs, table) },
		"signerinfo": func() (migrate.Versioned, error) { return viewpg.NewSignerInfoStore(dbs, table) },
		"auditinfo":  func() (migrate.Versioned, error) { return viewpg.NewAuditInfoStore(dbs, table) },
		"endorsetx":  func() (migrate.Versioned, error) { return fabricpg.NewEndorseTxStore(dbs, table) },
		"metadata":   func() (migrate.Versioned, error) { return fabricpg.NewMetadataStore(dbs, table) },
		"envelope":   func() (migrate.Versioned, error) { return fabricpg.NewEnvelopeStore(dbs, table) },
		"vault":      func() (migrate.Versioned, error) { return fabricpg.NewVaultStore(dbs, table) },
	} {
		v, err := newStore()
		require.NoError(t, err)
		names[store] = v.StoreName()
	}
	return names
}

// versioned is a migrate.Versioned with the given name and steps.
type versioned struct {
	name  string
	steps []migrate.Step
}

func (v versioned) StoreName() string     { return v.name }
func (v versioned) Steps() []migrate.Step { return v.steps }

// snapshotQueries list the catalog of the public schema: columns, indexes, constraints,
// sequences, functions and triggers, one sorted line each.
var snapshotQueries = []string{
	`SELECT format('column %s.%s %s %s default=%s pos=%s', table_name, column_name, data_type, is_nullable, coalesce(column_default, '-'), ordinal_position)
	 FROM information_schema.columns WHERE table_schema = 'public'`,
	`SELECT format('index %s', indexdef) FROM pg_indexes WHERE schemaname = 'public'`,
	`SELECT format('constraint %s %s %s', conrelid::regclass, conname, pg_get_constraintdef(c.oid))
	 FROM pg_constraint c JOIN pg_namespace n ON n.oid = c.connamespace WHERE n.nspname = 'public'`,
	`SELECT format('sequence %s', sequence_name) FROM information_schema.sequences WHERE sequence_schema = 'public'`,
	`SELECT format('function %s(%s) %s', proname, pg_get_function_identity_arguments(p.oid), prosrc)
	 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'public'`,
	`SELECT format('trigger %s', pg_get_triggerdef(t.oid))
	 FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
	 WHERE n.nspname = 'public' AND NOT t.tgisinternal`,
}

// snapshot returns the catalog of the public schema and the rows of each of its tables, sorted.
func snapshot(t *testing.T, q migrate.Execer) string {
	t.Helper()
	var b strings.Builder
	for _, query := range snapshotQueries {
		for _, l := range lines(t, q, query+" ORDER BY 1") {
			b.WriteString(l + "\n")
		}
	}
	// The openers table holds rows only Migrate writes, so its rows are left out; its schema is not.
	for _, table := range lines(t, q, "SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = 'public' AND tablename NOT LIKE '%schema_openers' ORDER BY 1") {
		for _, l := range lines(t, q, "SELECT r::text FROM "+table+" r ORDER BY 1") {
			b.WriteString("row " + table + " " + l + "\n")
		}
	}
	return b.String()
}

// lines returns the single text column of every row of query.
func lines(t *testing.T, q migrate.Execer, query string) []string {
	t.Helper()
	rows, err := q.QueryContext(t.Context(), query)
	require.NoError(t, err, query)
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var l string
		require.NoError(t, rows.Scan(&l))
		out = append(out, l)
	}
	require.NoError(t, rows.Err())
	return out
}
