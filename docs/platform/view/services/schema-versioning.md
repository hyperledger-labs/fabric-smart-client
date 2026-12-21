# Schema versioning

This page is for developers who write a store. It describes how a store declares
its schema steps so that FSC migrates it.
[Database drivers](db-driver.md#schema-versions) describes how a driver runs the
steps when it opens a store, and [Schema migrations](schema-migrations.md) how
an operator runs them.

## Versioning an application store

A store adopts versioning by adding two methods next to `CreateSchema`.
`StoreName` returns the store's primary table name, and `Steps` returns every
step in order, starting at version 1:

```go
func (s *OrderStore) StoreName() string { return s.table }

func (s *OrderStore) Steps() []migrate.Step {
	return []migrate.Step{
		{Version: 1, Name: "create orders", SQL: []string{
			"CREATE TABLE IF NOT EXISTS " + s.table + " (id TEXT PRIMARY KEY, amount BIGINT NOT NULL)",
		}},
		{Version: 2, Name: "add orders.note", SQL: []string{
			"ALTER TABLE " + s.table + " ADD COLUMN note TEXT NOT NULL DEFAULT ''",
		}},
	}
}
```

Write step 1 with `IF NOT EXISTS` so that it accepts a database created by the
store's earlier `CreateSchema`. A step must leave the store readable by binaries
that lack it, unless it is a contract step.

> [!IMPORTANT]
> Never edit, reorder or remove a released step: a database that
> applied it does not run it again. Do not mark a step as a contract step after
> its release either: `Step.Hash` covers the flag.

## Contract steps

Dropping a column, changing a type or moving data into a new form breaks
binaries that still read the old form. Split such a change in two:

1. An expand step adds the new form, and the store code of the same release
   writes both forms and reads the new one, falling back to the old one.
   Binaries of the previous release keep working.
2. A contract step, in a later release, copies rows that are still only in the
   old form and then drops it. Set `Contract: true`:

   ```go
   {Version: 3, Name: "drop orders.amount_text", Contract: true, SQL: []string{
   	"UPDATE " + s.table + " SET amount = CAST(amount_text AS BIGINT) WHERE amount IS NULL",
   	"ALTER TABLE " + s.table + " DROP COLUMN amount_text",
   }},
   ```

```mermaid
flowchart TD
    accTitle: Expand and contract across releases
    accDescr: Release N reads and writes the old form. Release N+1 ships the expand step, which runs at startup; its store code writes both forms and reads the new one, falling back to the old. Release N+2 ships the contract step, which does not run at startup on an existing store. Once every replica runs N+2, the operator runs node migrate --contract, which copies the rows still only in the old form, drops it and raises readable_by, so binaries without the step refuse the store. Release N+3 or later can mark the step Required and then refuses a store on which it has not run.
    N[Release N<br/>reads and writes the old form]
    N1[Release N+1: expand step, run at startup<br/>writes both forms, reads the new one]
    N2[Release N+2: ships the contract step<br/>it waits on an existing store]
    C[Contract step ran: old form dropped,<br/>binaries without the step refuse the store]
    L[Release N+3 or later: Required<br/>refuses a store on which the step has not run]
    N -->|upgrade| N1
    N1 -->|upgrade| N2
    N2 -->|every replica on N+2:<br/>node migrate --contract| C
    N2 -->|later release| L
```

Backfill before dropping: until the operator runs the step, replicas of the
previous release may have kept writing the old form. On a store that existed
before, a node does not run a contract step at startup, only
`node migrate --contract` does (see
[Contract steps](schema-migrations.md#contract-steps)), so the release that
ships the step serves the store both before and after it and must not depend on
the step having run. A new store runs every step at startup. `StoreName` must be
the store's primary table: a store without a version row whose table exists
counts as existing. The step runs in one transaction; see
[Rewriting a large table](#rewriting-a-large-table) for what that costs.

Once a release no longer needs to serve the store before the step, for example
to drop the code that writes the old form, set `Required: true` on the step in
that release. Its binary then refuses the store until `node migrate --contract`
has run the step. `Step.Hash` does not cover `Required`, so a release may
require a step an earlier release shipped; only a contract step can be
required. Require a step only in a release whose previous release knows it, so
that operators can run the step before they upgrade.

`Step.Hash` is a SHA-256 over a step's version, name, SQL and `Contract` flag.
The `migrate/migratetest` package checks a store's steps against a golden file
with one line per step, `<version> <hash> <name>`, and fails when a recorded
line changes or disappears. New steps are appended by running the test with
`FSC_UPDATE_STEPS=1`, which never rewrites a recorded line. Build the store with
fixed table names, since steps embed them:

```go
func TestOrderStoreSteps(t *testing.T) {
	s, err := NewOrderStore(&sqlstore.RWDB{}, "orders")
	require.NoError(t, err)
	migratetest.CheckSteps(t, "testdata/steps/orders.steps", s.Steps())
}
```

The FSC stores keep their golden files under
`internal/view/storage/schema/testdata/steps` and
`internal/fabric/storage/schema/testdata/steps`, one per dialect and
store. On every pull request, `scripts/check-step-files.sh` checks that each
step file of the latest release tag is a line prefix of the file at HEAD, so a
step cannot be changed in the golden file and the code together. A golden file
that moved since the release is compared at the path that git's rename detection
finds for it. The hash does not cover a step's `Go` function.

A store outside FSC that keeps fixtures of its past releases can reuse the
helpers the FSC fixture tests use, from the same package:

- `ReadFixture(tb, dir, file)` returns a fixture file after checking it against
  the directory's `SHA256SUMS`.
- `FixtureVersions(tb, dir)` lists the `vX.Y.Z` directories of a fixture root.
- `DumpPostgres(ctx, db)` returns a `Dump` of the public tables of a Postgres
  database: columns, constraints, indexes, the tables' triggers and the
  functions they call, and the rows, hex encoded. Its JSON form is the format of
  the FSC Postgres fixtures.
- `RestorePostgres(tb, db, dump)` recreates a `Dump` in an empty database: the
  tables, their indexes and serial sequences, then the rows, then the foreign
  keys, and then the functions and triggers, so that no trigger runs on the
  restored rows. A column default or check constraint that calls a
  user-defined function fails the restore, since only the functions that
  triggers call are dumped.

The dump covers tables, their triggers and the functions those triggers call.
Views, functions that no trigger calls and the identity of identity columns,
which are dumped as plain columns, are not dumped.

A store whose databases may have received manual changes before it adopted
versioning needs a step 1 that converges from each of them. Create the table in
`SQL` with every column, and probe the catalog in `Go` before each change to an
existing table instead of assuming a starting layout:

```go
{Version: 1, Name: "create orders", SQL: []string{
	"CREATE TABLE IF NOT EXISTS " + s.table + " (id TEXT PRIMARY KEY, amount BIGINT NOT NULL, note TEXT NOT NULL DEFAULT '')",
}, Go: func(ctx context.Context, q migrate.Execer) error {
	// Postgres: SELECT EXISTS (SELECT 1 FROM information_schema.columns
	//           WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)
	var has bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info($1) WHERE name = $2)", s.table, "note").Scan(&has); err != nil {
		return err
	}
	if has {
		return nil
	}
	_, err := q.ExecContext(ctx, "ALTER TABLE "+s.table+" ADD COLUMN note TEXT NOT NULL DEFAULT ''")
	return err
}},
```

On a new store the table the `SQL` created has the column, so the `Go` function
changes nothing. On Postgres, `ADD COLUMN IF NOT EXISTS` does the same in `SQL`.

A step whose change SQL cannot express sets `Go`, which runs after the step's
`SQL` in the same transaction. Typical cases are a backfill computed in Go and a
SQLite table rebuild. The function runs its statements through the
`migrate.Execer` it receives and must not begin, commit or roll back a
transaction. If it returns an error, the step rolls back, `SQL` included. On a
new SQLite store with a pending contract step, every step before it rolls back
too (see [Database drivers](db-driver.md#schema-versions)):

```go
{Version: 3, Name: "backfill orders.hash", SQL: []string{
	"ALTER TABLE " + s.table + " ADD COLUMN hash TEXT",
}, Go: func(ctx context.Context, q migrate.Execer) error {
	// read rows with q.QueryContext, close them, then write with q.ExecContext
	return nil
}},
```

Prefer `SQL`, and use `Go` only for what SQL cannot express:
`node migrate --sql` prints a step's `SQL` for a DBA's schema-change tool but
cannot print its `Go` (see
[Reviewing migrations with a schema-change tool](schema-migrations.md#reviewing-migrations-with-a-schema-change-tool)).
A step's `Go` must do nothing on a new, empty store, right after the step's
`SQL`, so that the script of a new database is complete; on an existing store
the script stops before a pending step with `Go`. A test runs the `Go` of every
step that `migrate.Schemas()` lists against a new Postgres database and fails if
it changes anything.

The rules for released steps cover the Go function too: a database that applied
the step never runs a changed function body. A step that rewrites existing data
needs a test that checks the rewritten values; the fixture tests under
`internal/fabric/storage/schema/testdata` only check that the rows they
wrote still read back after every step.

A store built through the FSC constructors is migrated automatically. A store an
application builds with its own constructor calls
`migrate.CreateSchema(ctx, writeDB, dialect, tablePrefix, store, opts...)` in
place of `CreateSchema(ctx)`, with `opts` from the persistence's
`ConfigReader.MigrateOptions()`, plus `migrate.WithCheckOnly()` when the
persistence sets `skipCreateTable: true`, as the FSC constructors do. On
SQLite, pass the single-connection write pool. To honor the persistence's
`queryTimeout`, derive each statement's context with
`sqlstore.QueryTimeout(cfg.QueryTimeout).Context(ctx)`, and close an iterator
of rows with `sqlstore.NewWrappedIteratorWithCancel`, so that the deadline
lasts until the rows are read.

A table that several stores use is versioned by one of them, its owner: only the
owner lists steps for the table, so the table has a single row in the versions
table. Each store migrates when it is opened, so steps that depend on another
store's tables, for example through a foreign key, run after that store has been
opened.

To have `node migrate` reach the store and `node version --json` report its
steps, see
[Reaching stores from `node migrate`](db-driver.md#reaching-stores-from-node-migrate)
and [Reporting store schemas](db-driver.md#reporting-store-schemas).

## Rewriting a large table

Every step runs in one transaction, however many rows it touches. A step that
only changes the schema, such as `CREATE TABLE`, `ADD COLUMN` or `DROP COLUMN`,
is quick on a table of any size. A step that rewrites or deletes rows takes time
in proportion to the table, and until it commits:

- on Postgres, it holds the lock of every row it wrote, so a replica that writes
  one of those rows waits;
- on SQLite, it holds the database's write lock, so every other writer of the
  file waits, up to its `busy_timeout`;
- a contract step also holds its lock on the prefix's openers table, so no node
  opens any store under the prefix;
- a crash, or a `transaction_timeout` (Postgres 17 and later) shorter than the
  step, rolls back the whole rewrite, and the next run starts from the first
  row; `statement_timeout` and `lock_timeout` bound each statement and each lock
  wait, not the step;
- on Postgres, vacuum cannot reclaim the old row versions, so the table grows by
  up to the size of the rewritten rows.

This matters most for a contract step, which `node migrate --contract` runs
while replicas of the store keep working, and for any step on a database that
replicas share. A step needs to be split into batches, each in its own
transaction, when all of these hold:

1. it rewrites or deletes rows, through `Go` or an `UPDATE` or `DELETE` over the
   table;
2. its table grows without bound, with the ledger or with traffic: the vault's
   state and status tables, the endorse-tx store, the KVS, or an application
   table that grows the same way;
3. it runs longer than 30 seconds on Postgres over a table of one million rows.
   Measure this with a benchmark in the change that adds the step.

`migrate.Step` has no batched form. A step that meets all three conditions
needs one first; see
[issue #2483](https://github.com/hyperledger-labs/fabric-smart-client/issues/2483).
