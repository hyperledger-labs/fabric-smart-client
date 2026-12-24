# FSC node CLI reference

## Overview

FSC nodes are Go applications that embed the Fabric Smart Client library. You
create a custom node application that registers your views (business logic) and
starts the FSC node.

## Creating a node application

FSC nodes require a Go application that embeds the FSC library:

```go
package main

import (
    "log"

    "github.com/hyperledger-labs/fabric-smart-client/node"
    "github.com/hyperledger-labs/fabric-smart-client/node/cli"
    sdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
    "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func main() {
    n, err := node.New("")
    if err != nil {
        log.Fatalf("failed creating node: %v", err)
    }
    if err := n.InstallSDK(sdk.Compose(n, &sdk.Module{})); err != nil {
        log.Fatalf("failed installing SDK: %v", err)
    }
    cli.Execute(n, func() error {
        registry, err := viewservice.GetRegistry(n)
        if err != nil {
            return err
        }
        return registry.RegisterFactory("init", &InitiatorViewFactory{})
    })
}
```

`node.New("")` reads `core.yaml` from `FSCNODE_CFG_PATH`, or else from the
current directory or `/etc/hyperledger-labs/fabric-smart-client-node`, and
returns an error for a file it cannot read or parse. `cli.Execute` runs the
commands below under a root command named after the binary, so help text and
shell completion use that name, and exits with the [exit code](#exit-codes) of a
failing command. Its second argument, which may be `nil`, is the setup function.
It runs only for `node start`, after the SDK is installed and before the node
serves, so the views it registers are there for the first session or view call.
When it returns an error, the node stops and the command exits 1.

Build your node:

```bash
go build -o mynode .
```

### Using your own entry point

An application with its own cobra tree adds the commands to its root:

```go
root := &cobra.Command{Use: "myapp"}
root.AddCommand(cli.Commands(n, setup)...)
if err := root.Execute(); err != nil {
    os.Exit(cli.ExitCode(err))
}
```

`cli.Commands` returns `node` (with `start`, `migrate` and `peers`) and
`version`. They behave as under `cli.Execute`, and `version` prints the name of
your root command.

An application without any of these commands runs the node directly:

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()
if err := n.Install(ctx); err != nil {
    log.Fatal(err)
}
// register views here
if err := n.Start(ctx); err != nil {
    log.Fatal(err)
}
<-ctx.Done()
stop() // a second signal now ends the process instead of waiting for the drain
if err := n.Stop(context.WithoutCancel(ctx)); err != nil {
    log.Print(err)
}
```

`Start` runs `Install` itself when it has not run. Cancelling the context
passed to `Start` does not stop the node: `Stop` drains running views first;
see [shutdown](../platform/view/services/shutdown.md). The context passed to
`Stop` bounds the shutdown: once it is done, `Stop` stops without waiting for
running work. `Stop` returns the errors of the SDKs and, when its context ended
before the SDKs had stopped, an error that wraps the context's error.
`n.Migrate(ctx, opts...)` does what `node migrate` does, with
`migrate.WithCheckOnly()`, `migrate.WithContract()`,
`migrate.WithForgetOpeners(...)` and `migrate.WithSQLOutput(w)` in place of
`--check`, `--contract`, `--forget-opener` and `--sql`. `Migrate` calls on
different nodes in one process run one after the other.

## Commands

### `node start`

Start the FSC node.

**Usage:**

```bash
./mynode node start
```

**Description:**

Starts the FSC node that:

- Loads configuration from `core.yaml`
- Installs the SDKs, runs the setup function, then starts the SDKs
- Logs `Started peer with ID=[<fsc.id>]` once it serves
- Handles graceful shutdown on signals

**Configuration Required:**

The node requires a `core.yaml` file in:

- the directory `FSCNODE_CFG_PATH` names, if it is set, and only there
- otherwise the current directory, then
  `/etc/hyperledger-labs/fabric-smart-client-node`

See [Configuration Guide](../configuration.md) for complete configuration
options.

**Examples:**

1. **Start with default configuration:**

   ```bash
   # Looks for ./core.yaml
   ./mynode node start
   ```

2. **Start with custom configuration path:**

   ```bash
   export FSCNODE_CFG_PATH=/etc/fsc
   ./mynode node start
   ```

3. **Start with profiling enabled:**

   ```bash
   export FSCNODE_PROFILER=true
   ./mynode node start
   ```

4. **Start in background:**

   ```bash
   nohup ./mynode node start > node.log 2>&1 &
   ```

### `node migrate`

Prepare the schema of every store the node uses and exit.

**Usage:**

```bash
./mynode node migrate             # run the pending schema steps up to the first contract step (all on a new store)
./mynode node migrate --check     # run nothing; exit 10 and list the pending steps if there are any
./mynode node migrate --sql > fsc.sql  # run nothing; print the pending steps as a Postgres script
./mynode node migrate --contract  # also run contract steps, once no older binary opens the store
./mynode node migrate --contract --forget-opener node1  # first delete node1's rows in the openers table
```

The command reads the same configuration as `node start` and installs every SDK,
which loads the node's identities, but starts no server, P2P or delivery. It
then opens each store the SDKs register (see
[Reaching stores from `node migrate`](../platform/view/services/db-driver.md#reaching-stores-from-node-migrate)),
with `skipCreateTable` set to `false` for this run, or to `true` with `--check`.
It opens every store even if one fails, and reports each failing store. With
`--check` it does so even when installing an SDK fails on a store, so a store
may be listed twice. Before connecting to Postgres it logs the host, database
and role of each persistence, never the password. A store that would fall back
to memory, because it names no persistence and `fsc.persistences.default` is not
defined, fails the command. Run it before starting nodes that use
`skipCreateTable: true`; see
[Schema migrations](../platform/view/services/schema-migrations.md).

Without `--contract` the command, like a starting node, stops before a contract
step and does not count it as pending, except on a new store, which runs them
anyway. With `--contract` it runs contract steps.
`--check --contract` counts them as pending, marks them `(contract)`, and exits
12 if a binary that lacks one opens the store. `--forget-opener <fsc.id>`,
repeatable, deletes that node's rows from each store's openers table before any
step runs; it cannot be combined with `--check` or `--sql`. See
[Contract steps](../platform/view/services/schema-migrations.md#contract-steps).

`--sql` runs no step and, like `--check`, opens every store with
`skipCreateTable: true`; it only reads the catalog and the versions and openers
tables. It prints the pending steps of every store to standard output as a SQL
script, and the log lines go to standard error. Each step of the script fails
unless the store is still at the version before it, so print the script again
after `node migrate` has run. A store reached twice is printed once. On
an existing store the script stops before the first pending step that runs Go
code, and the command exits 13; the other stores are still printed. Contract
steps are printed only with `--contract`, which also exits 12 while a binary
that lacks one opens the store; a store that requires a contract step the script
leaves out exits 10, as with `--check`. A store on SQLite fails the command:
`--sql` supports Postgres only. See
[Reviewing migrations with a schema-change tool](../platform/view/services/schema-migrations.md#reviewing-migrations-with-a-schema-change-tool).

| Exit code | Meaning                                                                                                                                              |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`       | every store is current (or, without `--check`, has been migrated); with `--sql`, the script of every store was printed                               |
| `10`      | `--check`: steps are pending; each pending store and its steps are listed. Also without `--check`: a store requires a contract step that has not run |
| `11`      | a store's schema is newer than this binary (`migrate.ErrSchemaTooNew`)                                                                               |
| `12`      | `--contract`, also with `--check`: a store is opened by a binary that lacks a pending contract step (`migrate.ErrOlderOpener`); the nodes are listed |
| `13`      | `--sql`: an existing store has a pending step that runs Go code (`migrate.ErrGoStep`); its script stops before it. Run `node migrate` for that step  |
| `1`       | the command could not run or could not check or migrate a store: configuration, connection, lock or step failure                                     |
| `2`       | invalid arguments; no store was opened                                                                                                               |

When stores fail for different reasons, the code is the first of `1`, `11`,
`12`, `13`, `10` that applies. An unknown flag or argument exits 2, and `--help`
connects to nothing.

### `node peers --check`

Check, before a rollout, that this binary can still talk to the node's peers.

**Usage:**

```bash
./mynode node peers --check
```

The command reads the node's configuration, as `node start` does, but installs
no SDK and opens no database. It refuses the resolver entries the node refuses,
and like the node it uses only the first entry of each name; later entries of a
name are bound to it and never dialed. For each such entry that has a `P2P`
address, other than the node itself, it dials the peer over WebSocket P2P with
the node's identity and TLS settings, checks that the peer's TLS certificate
belongs to the resolver's identity, reads the
[preamble](../platform/view/services/comm/readme.md) the peer sends on the
upgrade response, and disconnects. It opens no session and starts no view, so
the peer runs nothing. Each peer gets 10 seconds.

For each peer it prints the peer's FSC version and framing epoch and, per
component, both ranges and the version they use, the highest one in both ranges.
A component the peer does not announce counts as version 1, and so does every
component of a peer of a release without preambles, as in a session: the check
fails if version 1 is outside this binary's range, such as for `fabric` and
`chaguar`. A v0.31 peer announces `chaguar` only as `fabricx`, so the check
fails on `chaguar` for it. Run the new binary with the node's configuration and
key material.
Only `fsc.p2p.type: websocket` is supported; with libp2p the command exits 1.
The command loads the node's identity with the KMS driver that
`fsc.identity.type` names, `file` or `pkcs11`, and signs the TLS handshake with
its key, also with a key in an HSM. A `pkcs11` identity needs a binary built
with `-tags pkcs11`. For a driver an application adds, the command exits 1.

| Exit code | Meaning                                                                                         |
| --------- | ----------------------------------------------------------------------------------------------- |
| `0`       | every peer is compatible                                                                        |
| `14`      | a peer sent a preamble this binary refuses, or a component's ranges do not overlap              |
| `1`       | a peer could not be reached, or the command could not run: configuration, identity or transport |
| `2`       | invalid arguments, including a missing `--check`; nothing was dialed                            |

When peers fail for different reasons, `1` wins over `14`.

### `version`

Display version information.

**Usage:**

```bash
./mynode version
```

**Output:**

```text
mynode:
 Go version: go1.27.5
 OS/Arch: darwin/arm64
 FSC version: v0.28.0
 Application: github.com/acme/app v1.4.0
 Revision: 7c647bd239b9e626ec4f02d4a2cca157c251e264 (modified)
```

With `--json` it prints one JSON object for release tooling:

```json
{
  "fsc_version": "v0.28.0",
  "app_module": "github.com/acme/app",
  "app_version": "v1.4.0",
  "vcs_revision": "0123abcd",
  "vcs_modified": false,
  "framing_epoch": 1,
  "components": [{"name": "view", "min": 1, "max": 1}, {"name": "fabric", "min": 1, "max": 2}, {"name": "chaguar", "min": 1, "max": 2}],
  "stores": [{"type": "vault", "dialect": "postgres", "steps": [{"version": 1, "name": "create tables", "hash": "a9dffb69…", "contract": false}]}]
}
```

**Description:**

- Shows program name, the Go version used to build, and the OS and architecture
- `FSC version` is the Fabric Smart Client module the binary was built with;
  with a `replace` in `go.mod` it is the replacement's version, or `(devel)` for
  a local directory
- `Application` is the main module and its version; a build from a local
  checkout prints a pseudo-version or `(devel)`, and a binary without build info
  prints `unknown`
- `Revision` is the main module's VCS revision, with `(modified)` for a dirty
  working tree, and `unknown` when the build recorded no VCS information (e.g.
  `go build -buildvcs=false`)
- `--json` prints the same build info, empty instead of `unknown`, with
  `vcs_modified` for a dirty tree; `framing_epoch` and `components` are what the
  binary sends in its stream preamble: FSC's components and those the
  application registers with `preamble.RegisterComponent`; `stores` lists, per
  SQL dialect, every store type the binary's SDKs register when they are built,
  with its schema steps, `migrate.Step.Hash` and `contract`, true for a contract
  step: once it ran, binaries without it refuse the store, so rolling back past
  it is a restore (the memory driver uses the `sqlite` steps). The view
  module registers the view stores and the Fabric module the Fabric stores, so
  a binary without the Fabric module lists only the view stores; see
  [Reporting store schemas](../platform/view/services/db-driver.md#reporting-store-schemas).
  Hashes are those of a node without a table prefix, since the step SQL names
  the tables
- The field names are a contract for release tooling: fields are added, never
  renamed or removed
- `version` reads no configuration and opens no database, so it runs on a build
  machine without `core.yaml`. Without one, `node migrate` and
  `node peers --check` exit 1 with the missing-file error, and `node start`
  fails with it like any other start error

## Environment variables

All environment variables of the node command use the `FSCNODE_` prefix. Keys of
`core.yaml` are overridden with the `CORE_` prefix instead, for example
`CORE_LOGGING_SPEC=debug`; see
[overriding configuration keys](../configuration.md#overriding-configuration-keys).

### `FSCNODE_CFG_PATH`

**Description:** Path to directory containing `core.yaml`

**Type:** String (directory path)

**Default:** unset; the node then searches `./` (current directory), then
`/etc/hyperledger-labs/fabric-smart-client-node` if it exists

**Example:**

```bash
export FSCNODE_CFG_PATH=/etc/fsc
./mynode node start
```

### `FSCNODE_PROFILER`

**Description:** Enable Go profiling for performance analysis

**Type:** Boolean (`true` or `false`)

**Default:** `false`

**Example:**

```bash
export FSCNODE_PROFILER=true
./mynode node start
```

When enabled, the following profiling data files are written to the directory
that `FSCNODE_CFG_PATH` names, or to the working directory when it is unset:

- `cpu.pprof` - CPU profiling data
- `mem-heap.pprof` - Memory heap profiling
- `mem-allocs.pprof` - Memory allocations profiling
- `mutex.pprof` - Mutex contention profiling
- `block.pprof` - Blocking profiling

These files can be analyzed using Go's pprof tool, for example:

```bash
go tool pprof cpu.pprof
```

## Signal handling

The FSC node handles these signals for graceful shutdown:

| Signal            | Behavior          |
| ----------------- | ----------------- |
| `SIGINT` (Ctrl+C) | Graceful shutdown |
| `SIGTERM`         | Graceful shutdown |

A graceful shutdown drains the node, gives running views up to
`fsc.shutdown.drainTimeout` to finish, and then stops its components within
`fsc.shutdown.teardownTimeout`. [Graceful shutdown](../platform/view/services/shutdown.md#order)
gives the order and what each step waits for.

The node handles the signals only once it has started. Until then, during
install, setup and start, SIGTERM ends the process at once, as for
`node migrate`, with no shutdown: a node that waits for the Postgres migration
lock stops on SIGTERM. So does SIGINT, unless the process was started with
SIGINT ignored, as a non-interactive shell does for a job run with `&`. A shell
reports such an exit as 130 for SIGINT and 143 for SIGTERM. This holds as long
as the application installs no signal handler of its own. With
`FSCNODE_PROFILER` set, such an exit writes no profiles.

> [!NOTE]
> The node listens for both signals with Go's `signal.Notify`. A second SIGINT
> or SIGTERM during the shutdown skips the rest of the drain. On Windows, Ctrl+C
> and Ctrl+Break arrive as `os.Interrupt` and trigger the same shutdown.

## Exit codes

| Code                  | Meaning                                                                                                                      |
| --------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `0`                   | Clean shutdown                                                                                                               |
| `1`                   | Error during startup or operation                                                                                            |
| `2`, `10` to `14`     | `node migrate` and `node peers --check`; see [`node migrate`](#node-migrate) and [`node peers --check`](#node-peers---check) |
| `130`, `143`          | SIGINT or SIGTERM, as a shell reports it, during `node migrate`, `node peers` or before `node start` has started the node    |
