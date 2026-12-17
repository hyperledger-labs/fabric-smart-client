# Schema migrations

Every FSC store records its schema version in `<prefix>_schema_versions` (see
[Database layout](database-layout.md#schema-versions-table)) and runs its
pending schema steps when it is opened. This page is for operators, including
those whose DBA applies schema changes with a separate tool;
[Database drivers](db-driver.md#schema-versions) describes the mechanism, and
[Rolling upgrades](../../../upgrade/rolling-upgrade.md) the order of an upgrade
across nodes.

## First start after an upgrade

A node that opens a store with pending steps runs them before the store is used.
Replicas that share a Postgres database take an advisory lock per table prefix:
one runs the steps, the others wait, then find nothing pending. Every 10 seconds
a waiting node logs the session that holds the lock:

```text
store [fsc_kvs]: waiting 40s for the migration lock on [fsc_schema_versions], held by pid 4711 (application_name [mynode-0], state active, statement running for 00:00:38.2)
```

The node waits without limit, so a replica behind a long step keeps waiting. Set
`fsc.storage.migrationLockTimeout` (see
[Configuration](../../../configuration.md)) to make it fail instead, with an
error that names the holder. Set `application_name` in each node's `dataSource`
to its pod name so the log names the holding pod. The state and statement time
of a session of another role show as `unknown` unless the waiting role has
`pg_read_all_stats`. On SQLite a second process on the same file waits up to
`busy_timeout`.

Step 1 of every store creates its tables if they are missing. On the vault and
the KVS it also converts an older layout: a Postgres vault `pkey` column of type
`TEXT` becomes `BYTEA`, and a primary key of `(pkey, ns)` becomes `(ns, pkey)`.
On a large vault this rewrites the table under an exclusive lock and can take a
long time.

The view stores and the vault of each configured channel migrate before the web
listener starts: the Fabric module opens the channels in its `Init`. Until the
listener is up, `/healthz` and `/readyz` do not answer, so a liveness probe can
restart a node in the middle of a long conversion. Give the first start after
an upgrade a startup probe with enough time, or run `node migrate` first. The
vault of a network added at runtime migrates while the listener runs:
`/healthz` answers 200 and `/readyz` answers 503 with reason `migrating`, so a
load balancer sends the node no traffic.

Back up the database before the first start. A converted `TEXT` vault must never
be used by an FSC version that stores `pkey` as `TEXT` (see the warning in
[Configuration](../../../configuration.md)), and rolling back across step 1
means restoring the backup. After that, rolling a binary back to an earlier
release is free until a contract step has run (see
[Contract steps](#contract-steps)): a binary refuses only a store whose
`readable_by` is above the highest step it knows.

## Running migrations separately

Set `skipCreateTable: true` on the persistence and run `node migrate` from a Job
or init container with the same `core.yaml` and key material as the node:

```bash
./mynode node migrate --check || ./mynode node migrate
```

`node migrate` exits 0 when every store is current (or, without `--check`, has
been migrated), 10 when `--check` finds pending steps, 11 when a store was
migrated by a newer binary, 12 when `--contract` finds a store opened by a
binary without a pending contract step, 13 when `--sql` finds a pending step
that runs Go code on an existing store, 1 when it could not check or migrate a
store, and 2 on invalid arguments. `--check` opens every store and lists each
pending one with its steps, for example
`store [fsc_kvs] is at version 0, binary expects 1; pending: step 1 [create table]`.
A store that names no persistence while `fsc.persistences.default` is not
defined fails the command: it would use memory, and nothing would be migrated.

With `skipCreateTable: true` the node runs no step. An FSC store with pending
steps fails to open with `schema migration pending`, naming the store; this also
applies to stores opened after startup, such as a channel added at runtime.
`node migrate` reaches the stores the SDKs register at install time, which are
every view store, the Fabric endorse tx, metadata and envelope stores, and the
vault of every configured channel.

## Before rolling out a new binary

Run both checks with the new binary, the node's `core.yaml` and its key
material, before any node switches to it:

```bash
./mynode node migrate --check   # 10: steps pending, 11: the database is newer than this binary
./mynode node peers --check     # 11: a peer could not talk to this binary, 1: a peer is unreachable
```

`node version --json` lists the steps of every store the binary's SDKs register,
with their hashes, without a configuration. See
[Node CLI](../../../reference/node-cli.md).

## Database roles on Postgres

Use two roles. The migration role owns the FSC tables, because step 1 runs
`CREATE INDEX` and may run `ALTER TABLE` on them, and it creates
`<prefix>_schema_versions` and `<prefix>_schema_openers`. The node role needs
DML on the FSC tables, read access to the versions table, and `SELECT`, `INSERT`
and `UPDATE` on the openers table, where every open records the node with an
upsert; it runs with `skipCreateTable: true`:

```sql
CREATE ROLE fsc_migrate LOGIN PASSWORD '...';
CREATE ROLE fsc_node LOGIN PASSWORD '...';
GRANT CREATE ON SCHEMA public TO fsc_migrate;
-- tables created by an earlier release belong to the role that ran it:
REASSIGN OWNED BY old_node_role TO fsc_migrate;
-- tables that later steps create:
ALTER DEFAULT PRIVILEGES FOR ROLE fsc_migrate IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO fsc_node;
ALTER DEFAULT PRIVILEGES FOR ROLE fsc_migrate IN SCHEMA public
  GRANT USAGE ON SEQUENCES TO fsc_node;
-- after `node migrate` ran as fsc_migrate:
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO fsc_node;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO fsc_node;
REVOKE INSERT, UPDATE, DELETE ON fsc_schema_versions FROM fsc_node;
REVOKE DELETE ON fsc_schema_openers FROM fsc_node;
```

Run the last block after `node migrate` has created `fsc_schema_versions` and
`fsc_schema_openers`; before that the `REVOKE` statements fail.

Whoever can write the versions table decides which steps a node skips, so keep
write access to it with the migration role.

## Reviewing migrations with a schema-change tool

Where a DBA reviews every schema change and applies it with a tool such as
Liquibase or Flyway, `node migrate --sql` prints FSC's pending steps as a
Postgres script for the tool, and runs none of them:

```bash
./mynode node migrate --sql > fsc-schema.sql
```

The command loads the node's `core.yaml` and key material, like `node migrate`,
so the script names the deployment's real tables: they depend on each
persistence's table prefix and, for a vault, on the network and channel. It
only reads the catalog, `<prefix>_schema_versions` and
`<prefix>_schema_openers`, so the node role can run it. The log lines go to
standard error. For each table prefix the script holds:

- `CREATE TABLE IF NOT EXISTS` for `<prefix>_schema_versions` and
  `<prefix>_schema_openers`, as `node migrate` runs them;
- for each pending step of each store, a comment line
  `-- store [<store>] step <n> [<name>]`, then `BEGIN;`, a guard, the step's
  statements, the upsert of the store's row into `<prefix>_schema_versions`
  that `node migrate` runs after the step, and `COMMIT;`. With the row in
  place, a node with `skipCreateTable: true` opens the store.

The guard does what `node migrate` does before a step: it waits for the
migration lock, so the script and `node migrate` never run a step at the same
time, and it fails unless the store is still at the version before the step.
Before a contract step it also locks `<prefix>_schema_openers` and fails while a
binary that lacks the step opens the store. A script applies only to the state
it was printed from: once `node migrate` or another script has moved the store
on, a step the store has passed fails with
`store [<store>] is not at version <n>; print the script again` and changes
nothing, so print the script again. The guards are `DO $$ … $$` blocks; a tool
that splits a script on `;` must keep each block whole.

Some steps run Go code besides their SQL: step 1 of the vault and the KVS reads
the catalog before it converts an older layout, and the
[contract steps](#contract-steps) rewrite rows they decode in Go. A script
cannot hold that code. On a new store, one with neither a version row nor its
primary table, the Go code of a step has nothing to do, so the script covers a
new database completely. On an existing store the script stops before the first
pending step that runs Go code, with a comment that names it, and the command
exits 13 once it has printed every store. Apply the script, then run
`node migrate` as the migration role, which runs that step and the steps after
it.

Contract steps are printed only with `--contract`, as `node migrate` runs them
only then (a new store runs them anyway, so they are in its script). Like
`--check --contract`, `--sql --contract` exits 12 while a binary that lacks a
pending contract step opens the store. `--sql` supports Postgres only: a store
on SQLite fails the command.

A node trusts its store's row in the versions table, so a schema applied by
other means that differs from the steps fails only when a query reaches the
difference. Apply the script as printed, and print it with the binary that
will run on the database. `node migrate --check` lists the same steps by store
and name, and `node version --json` lists every step of every store, with a
`contract` flag.

To see the statements of an upgrade through a step that runs Go code, rehearse
on a copy of the production database:

1. As a role allowed to set `log_statement`, a superuser on plain Postgres,
   have the server log what the migration role changes in the sessions it opens
   from now on:

   ```sql
   ALTER ROLE fsc_migrate SET log_statement = 'mod';
   ```

2. Run `node migrate` against the copy as that role. To include the contract
   steps, also run `node migrate --contract` with a `--forget-opener <fsc.id>`
   for each node in `<prefix>_schema_openers`: the copy holds the opener rows of
   the production nodes, which still run the old binary, and forgetting them is
   safe only on a copy. The server log holds every DDL statement and every
   `INSERT`, `UPDATE` and `DELETE` of the run, including those the steps run
   from Go and the upserts into `<prefix>_schema_versions`. A statement with
   parameters is logged with placeholders, and the `DETAIL` line after it holds
   the values. A contract step logs one `UPDATE` per row it rewrites, with
   production data as values, so protect the log like the database. `mod`
   leaves out queries and `LOCK TABLE`; set `all` to also see the locks a step
   takes. Each step ends with its upsert into the versions table, so the log's
   timestamps show how long each step took.
3. Run `ALTER ROLE fsc_migrate RESET log_statement`.
4. Once approved, run `node migrate` against production as the migration role,
   with the node's `core.yaml` and key material, as a pipeline step of its own
   next to Liquibase or Flyway, before the nodes switch to the new binary. Run
   `node migrate --contract` only once every replica runs it, as
   [Contract steps](#contract-steps) describes.

Keep the tool off FSC's tables:

- Exclude every object FSC creates when diffing a database or generating a
  changelog: the tables and sequences whose names start with a persistence's
  table prefix, and the vault's `tx_id_<table>` indexes.
- Do not run a command that drops every object in a schema, such as Flyway's
  `clean` or Liquibase's `drop-all`, on a schema that holds FSC tables.
- Do not write `<prefix>_schema_versions` from the tool; see
  [Database roles on Postgres](#database-roles-on-postgres).

## When a node refuses to start

| Error                                                                                                              | Cause                                                                          | Action                                                                                               |
| ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------- |
| `store [...] is at version N, binary expects M; pending: step N [...]: schema migration pending; run node migrate` | `skipCreateTable: true` and the store has steps pending                        | Run `node migrate`, then start the node.                                                             |
| `store [...]: migration lock on [...] not granted within ...; held by pid N (...)`                                 | `fsc.storage.migrationLockTimeout` elapsed while another session held the lock | See [A node waits for the migration lock](#a-node-waits-for-the-migration-lock).                     |
| `store [...]: failed to record opener in [<prefix>_schema_openers]: ... permission denied`                         | The node role cannot write the openers table                                   | Grant `SELECT, INSERT, UPDATE` on it; see [Database roles on Postgres](#database-roles-on-postgres). |
| `store [...] needs version N, binary knows M: schema is newer than this binary supports`                           | A newer binary ran contract step N, which this binary lacks                    | Run a binary that knows step N, or restore a backup taken before the contract step.                  |
| `store [...]: step N [...]: required contract step has not run; run node migrate --contract`                       | The binary requires contract step N, which has not run on the store            | Run `node migrate --contract`; see [Contract steps](#contract-steps).                                |
| `store [...]: step N [...] failed`                                                                                 | A step failed and rolled back; earlier steps stay applied                      | Fix the cause in the wrapped error (often a missing privilege) and start again.                      |
| `table [...] primary key is (...), expected (ns, pkey)`                                                            | The table has a layout step 1 does not convert                                 | Fix the table by hand; step 1 left it unchanged.                                                     |
| `state table [...] stores pkey as [...], expected [bytea]`                                                         | The vault `pkey` column has a type other than `TEXT` or `BYTEA`                | Fix the column by hand.                                                                              |

## A node waits for the migration lock

A waiting node logs the holder's `pid` and `application_name` every 10 seconds.
A holder in state `active` whose statement keeps running is a step at work, such
as a vault rewrite; let it finish. A holder in state `idle` holds the lock
without migrating, for example a process that hangs after a step. Look at it,
then end its session; the lock is released with the session, and the step it was
running rolls back:

```sql
SELECT pid, application_name, state, now() - query_start AS running_for, query
FROM pg_stat_activity WHERE pid = 4711;
SELECT pg_terminate_backend(4711);
```

## Which binaries use a store

Every open of a store, including one with `skipCreateTable: true`, records the
node's `fsc.id` and the highest step its binary knows in
`<prefix>_schema_openers` (see
[Database layout](database-layout.md#schema-openers-table)). Replicas of one
node share an `fsc.id`; replicas on different binaries keep a row each. A row
stays after its replicas have been upgraded, because a row cannot tell a stopped
binary from one that still runs. `node migrate --contract` reads the table
before each contract step.

## Contract steps

Most steps only add tables, columns or indexes, and binaries without them keep
working on the store. A contract step drops or rewrites what such binaries read,
so it raises `readable_by` to its version and they refuse the store afterwards.

A node never runs a contract step when it starts, except on a new store: one
with neither a version row nor its primary table, such as in a new database.
Then it runs every step, unless an older binary opens the store meanwhile. A
store with tables but no version row, as v0.27 and earlier binaries leave it, is
not new. Otherwise the node runs the steps before the contract step, logs once
per open that the contract step is pending, and opens the store at its current
version; steps after the contract step wait too. `node migrate --check` lists
only the steps before the waiting contract step.
`node migrate --check --contract` also lists the contract step and those after
it, marked `(contract)`, and exits 12 if a binary that lacks the step opens the
store, so a pipeline learns before running `--contract` that it would be
refused. That check is a snapshot; `--contract` checks again under the lock.

A release can require a contract step that an earlier release shipped. Its
binary then refuses a store on which the step has not run: it runs the steps
before the contract step, fails with
`step N [...]: required contract step has not run; run node migrate --contract`,
and records no opener row. A binary that finds the step pending first waits for
the other migrator, so a replica that starts while another one runs the step on
a new store opens it once the step is done: on Postgres it waits for the
migration lock, on SQLite until the step commits or the store has an opener row,
for at most the connection's `busy_timeout`. `node migrate` and
`node migrate --check` exit 10 on such a store, and `node migrate --contract`
runs the step. A new store runs the step at once, so a node never refuses it.
The endorse-tx store and the vault require their step 2 (see the table below).

To run it, once every replica of every node that opens the store runs a binary
that knows the step:

```bash
./mynode node migrate --contract
```

Under the migration lock, and in the contract step's transaction, the command
reads `<prefix>_schema_openers`. While a row of the store names a `highest_step`
below the step's version, it refuses with exit code 12 and lists each such node,
the step it knows and when it last opened the store. The rows of upgraded
binaries stay, so after the last replica of a node is upgraded, forget the
node's rows in the same run:

```bash
./mynode node migrate --contract --forget-opener node1 --forget-opener node2
```

> [!CAUTION]
> `--forget-opener` deletes every row of that `fsc.id`, including
> those of binaries that know the step; they are recorded again at their next
> open. Forget a node only when none of its replicas runs an older binary: a
> replica that keeps running on the store is not refused until it opens the
> store again, and then reads a store it no longer understands until it does.

A binary that opens the store while the step runs waits for it, then refuses the
store and leaves no opener row. On Postgres the step locks the openers table of
the whole table prefix, so every open of a store with that prefix, by any
binary, waits until the step commits, and a node role's `lock_timeout` or
`statement_timeout` can fail it; on SQLite an open waits at most for the
connection's `busy_timeout`. Keep contract steps short, or run them while no
replica restarts.

A binary of v0.27 or earlier records no opener row, so the command cannot see
it. Startup does not run a contract step on a store such a binary created, but
`--contract` does. Before the first contract step of a store, make sure no node
runs such a binary.

A contract step that fails rolls back with its version and `readable_by`, so
older binaries keep working. Once it has run, rolling a binary back below it
means restoring a backup.

FSC's own contract steps:

| Store                                                | Step                                 | What it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| ---------------------------------------------------- | ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Endorse tx (`fsc_default_etx` by default)            | 2 `transactions as envelopes`        | Rewrites every stored JSON transaction as a protobuf `TransactionEnvelope`, 1000 rows at a time in key order, all in the step's transaction, and only where the envelope reads back as the same transaction. That comparison ignores what an envelope does not keep by design: the proposal (`TProposal`), which receivers rebuild from the signed proposal; nil against empty for `RWSet`, `TParameters` and `TTransient`; and the channel key, which the envelope's routing fields carry. Rows that do not convert stay as they are and are counted in one warning. A transaction that is not wrapped in a Fabric `SerializedTransaction` and carries no channel key, as Chaguar nodes of v0.27 write them, stays JSON: the store holds the transactions of every network of the node and cannot tell the platform of such a row. The warning counts these rows apart as "no channel key". A row whose key names a platform the binary has no transaction format for, such as a Chaguar row in a binary built without the Chaguar platform, stays JSON as well and is counted apart as "no format registered for their platform". A row that changed after the step read it keeps what was written. Afterwards the store writes envelopes. Binaries that read only JSON refuse the store, and binaries that require the step refuse it before. |
| Endorse tx (`fsc_default_etx` by default)            | 3 `platforms by their current names` | Fails if a stored envelope or the channel key of a stored JSON transaction names `fabricx`, the name of the Chaguar platform up to v0.31, and says to run `node migrate --contract` with v0.32.0, whose step 3 renames `fabricx` to `chaguar`; a row of a platform without a format in the binary does not fail it. Otherwise renames the platform of stored transactions that name it by an alias registered with `fabricpb.RegisterPlatformAlias` to its current name, except Fabric's: the `platform` field of an envelope and the platform of the channel key of a JSON transaction that step 2 left as JSON, 1000 rows at a time in key order, all in the step's transaction, and only rows that still hold what it read. It logs how many it renamed. Fabric rows keep their names, `generic` or `fabric`; step 4 renames them. It runs once no binary that writes an old name opens the store. v0.33 and later require it; binaries without the step refuse the store afterwards.                                                                                                                                                                                                                                                                                                                                                         |
| Endorse tx (`fsc_default_etx` by default)            | 4 `Fabric by its current name`       | Renames `generic`, the name of the Fabric platform up to v0.32, to `fabric`, and any other alias to its platform's current name, in the same fields and the same way as step 3, and logs how many it renamed. It runs once no binary that writes `generic` opens the store, so no aliased row remains after it. v0.33 does not require it and reads both names before and after it; binaries without the step refuse the store afterwards.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| Vault (`fsc_<network>__<channel>_vstate` by default) | 2 `metadata as protobuf`             | Rewrites the gob metadata of every state as a protobuf `VaultMetadata`, 1000 rows at a time in `(ns, pkey)` order, all in the step's transaction, and only where the protobuf reads back as the same map. Rows that do not convert stay gob and are counted in one warning. An empty map converts too and reads back as an empty map. A row whose metadata changed after the step read it, such as by a node that keeps running, keeps what that node wrote. Afterwards the vault writes protobuf. Binaries that read only gob refuse the vault, and binaries that require the step refuse it before.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |

Both stores keep reading the old form: rows the step leaves unconverted stay
readable, and so does what a replica of v0.28 or v0.29 writes before it notices
the step. Such a replica learns that the step has run only when it reopens the
store, so it writes the old form until then. A binary that requires the step
opens the store only after it has run, and then writes only the new form.

Each step rewrites its table in one transaction, under the migration lock. While
it runs, the node's own writes to the rows it has rewritten wait for it to
commit, and, on Postgres, every open of a store under the same table prefix
waits too (see above). On a large endorse-tx store or vault, run
`node migrate --contract` in a maintenance window.
