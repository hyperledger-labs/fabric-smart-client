# Conventions

## Code organization

- **Platform-specific code** → `platform/<platform-name>/`, in the package kind
  [What goes in which package](architecture.md#what-goes-in-which-package)
  names: the platform package, `driver/`, `services/<name>/` or `sdk/`
- **Integration tests** → `integration/<platform-name>/<test-name>/`
- **Libraries that import no platform code** → `pkg/` (for example
  `pkg/utils/`)
- **Implementation that is not API**, shared across platforms or modules →
  `internal/`; see [Module layout](architecture.md#module-layout)
- **Network orchestration** → `integration/nwo/`

## License headers

Every Go file starts with a license header that ends with the SPDX line
`SPDX-License-Identifier: Apache-2.0`. For example:

```go
/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/
```

The SPDX line is required and is the last line of the header; `goheader`
rejects text after it. Copyright lines above it are optional, and their
wording is up to the author: the author of a new file adds the copyright line
their organization asks for, if any, and a file with several copyright holders
has one line for each. A file derived from other work, such as Hyperledger
Fabric, keeps its original copyright line, year included.

Generated files carry the header too. counterfeiter prepends
`scripts/mock-header.txt`, which holds the SPDX line and no copyright line, to
every mock through its `-header` flag (see [Mocks](mocks.md#declaring-a-mock)).
protoc copies the comment above a `.proto` file's `syntax` line into the
generated Go code, so every `.proto` file starts with the same header.

`make checks` enforces the header in hand-written and generated files:
golangci-lint's `goheader` checks that the header comment of a hand-written Go
file carries the SPDX line, and `make license-headers` fails on any Go or
`.proto` file that git does not ignore, generated or not, that has no SPDX line
anywhere in it. CI runs `make license-headers` on every pull request.

## Error handling

Use `github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors`. Do
**not** build or wrap errors with `fmt.Errorf` (downstream projects such as
Panurus enforce this too).

Permitted constructors: `errors.New`, `errors.Errorf`, `errors.Wrap`,
`errors.Wrapf`, `errors.WithMessage`, `errors.WithMessagef`, `errors.Join`.

- Wrap with context: `errors.Wrapf(err, "context: %s", detail)`
- Combine multiple errors: `errors.Join(...)`
- Handle errors explicitly; don't discard them with the blank identifier.

## Godoc

Give every exported function, type, and package a Godoc comment. Keep
documentation short, precise, and behavior-focused.

- Start the comment with the identifier's name and describe what it does or
  represents **from the caller's perspective**.
- Document only what an API user needs, especially non-obvious behavior: error
  semantics, blocking or context behavior, concurrency guarantees,
  ownership/lifecycle requirements, defaults, side effects, security properties.
- Do **not** describe implementation details, internal call flows, or behavior
  that cannot be verified from the code, tests, or API contract. Never invent
  guarantees.
- Use complete sentences, consistent FSC terminology, and Godoc links such as
  `[Config]` when referring to other API elements.
- Prefer one accurate sentence over several speculative or redundant ones, and
  keep documentation stable under implementation refactoring.

## Exported interfaces

Adding a method to an exported interface breaks code outside FSC that
implements it, so a patch cannot do it, and from v1.0.0 on no release of the
same major version can (see
[The Go API of a patch](releasing.md#the-go-api-of-a-patch) and
[The Go API from v1.0.0 on](releasing.md#the-go-api-from-v100-on)). An interface
that applications call but must not implement gets an unexported method: methods
can then be added later without a break, since code outside FSC can only embed
it. An interface that exists to be implemented, such as a driver interface, gets
a new method through a new interface.

## Contexts

A function takes a `context.Context` when any of these holds:

- it does I/O, or calls something that does, even if only sometimes, such as on
  a first call that fills a cache;
- it can block or wait, on a peer, a channel, a lock held across I/O, or a
  timer;
- it calls something that takes a context;
- it is a method of a driver or extension interface whose implementations can
  reasonably do I/O that a caller needs to cancel, even when FSC's own
  implementation does none.

It takes none when it is a getter, a builder option, pure computation, or a
constructor that does no I/O. An interface method that may do I/O but that no
caller needs to cancel takes none either: every caller already has a context,
so an optional interface can add one later without a break (see
[Exported interfaces](#exported-interfaces)). `Sign` is such a method: a PKCS#11
signer talks to an HSM, yet no caller cancels a signature.

The shape:

- **First, named `ctx`.** The context is the first parameter. A caller never
  passes `nil`, and a function never replaces the context it was given with
  `context.Background()` or `context.TODO()`.
- **A parameter, never an option.** Not a functional option, and not a field of
  an options struct.
- **One function.** There is no `Foo` and `FooWithContext` pair; `Foo` takes
  the context.
- **Its own timeout applies on top.** A timeout the function sets itself is
  derived from the caller's context, with `context.WithTimeout(ctx, d)`, so the
  earlier of the two deadlines wins.
- **Siblings alike.** When one method of a type or interface takes a context,
  the sibling methods that could do I/O take one too, so a caller need not know
  which of them do.
- **Not stored.** A struct never keeps the context of a request it serves.
  Three kinds of struct hold a context on purpose: a component holds the
  context of its own lifetime, which it gets when it starts and which is
  cancelled when it stops; the object that represents a request, such as the
  view context, holds that request's context and returns it from `Context()`;
  and a message handed to another goroutine through a queue or a channel holds
  the context of the request that produced it, so that the consumer works under
  that request's deadline and trace.
- **Detached on purpose.** Work that must outlive its caller, such as a reply
  sent after the caller was cancelled or a rollback after a failed statement,
  runs on `context.WithoutCancel(ctx)`. It keeps the context's values, such as
  the trace span, and drops its cancellation and deadline.

```go
// The shape:
func (s *Store) Get(ctx context.Context, key string) ([]byte, error)

// Not this:
func (s *Store) Get(key string) ([]byte, error)
func (s *Store) GetWithContext(ctx context.Context, key string) ([]byte, error)
```

A `Stop` that waits, for goroutines, in-flight requests or a flush, and that
applications implement or replace takes a context, and its deadline bounds the
wait. A `Close()` that implements `io.Closer`, such as a storage driver's,
keeps its signature. The SDKs, the web and gRPC servers and `Node.Stop` do not
follow this rule yet; the issue
[Bound the shutdown by a context](https://github.com/hyperledger-labs/fabric-smart-client/issues/2843)
tracks them.

The `contextcheck` linter in `make lint` reports a function that calls
something taking a context without passing its own on. Where the detachment is
deliberate, the `//nolint:contextcheck` comment says why.

## Logging & monitoring

- Structured logging via `pkg/logging`. Framework code (`internal/`, `node/`,
  `pkg/`, `platform/`) never prints with `fmt.Print*`, `log.Print*`,
  `log.Fatal*`, `log.Panic*` or the `print`/`println` builtins: that output
  skips the node's format, levels and handler. `forbidigo` enforces this outside
  tests and the query chaincode, whose stdout goes to the peer's log. A CLI
  command that prints a result writes to `cmd.OutOrStdout()`.
- Raw state values, payloads, private keys and credentials are never logged at
  any level, in log lines or in error messages. Log a hash
  (`logging.SHA256Base64`), a length, or an identifier instead. A hash does
  not hide a short or guessable value, such as an amount, a flag or a version:
  hashing the likely candidates finds it. Log only the length of such a value.
- Handle an error or return it, not both: do not log an error and then return
  it, because the caller handles, wraps, logs or recovers from it. If the log
  line carries context the error lacks, move it into the error with
  `errors.Wrap` or `errors.Wrapf` from `pkg/utils/errors`. Keep the line where
  it reports a different event than the error, or where nobody else would log
  the failure (a goroutine, a callback whose error is dropped, a handler, a
  caller that recovers silently); in that second case, add a short comment
  saying why.
- OpenTelemetry for traces and metrics; OTLP setup lives in
  `platform/view/services/tracing`.
- Jaeger (tracing) and Prometheus (metrics) are the typical backends.

### Log levels

The [logging page](../platform/view/services/logging.md) explains levels,
logger names and formats to operators. Choose the level from what an operator at
the default (`info`) should see:

- **Debug**: details per transaction, message, session or query. Off in
  production.
- **Info**: lifecycle events: node start and stop, a network or channel
  becoming ready, a connection to an orderer, peer or committer established, a
  configuration change. A node in steady state writes no Info line per
  transaction.
- **Warn**: something went wrong and was handled: a connection lost, a retry, a
  reconnect, a dropped message, a fallback. Rare in a healthy node. Prefer a
  metric plus one Warn when a degraded state starts over one Warn per event when
  the path already has a counter.
- **Error**: something failed, nothing recovered it, and the error is not
  returned to a caller. An operator should look.

## Storage drivers

Registered into the `fsc-db-drivers` DI group (view stores) and the
`fabric-db-drivers` group (Fabric stores):

- **SQLite** (`modernc.org/sqlite`) — development.
- **PostgreSQL** (`github.com/jackc/pgx/v5`) — production.
- **Memory** — tests; also the fallback for a store that names no persistence
  when `fsc.persistences.default` is not defined.

Keys are compared bytewise and may contain U+0000 (composite keys). Bind them so
the column stores them verbatim — `BYTEA` on Postgres and for the SQLite KVS,
`TEXT` for the SQLite vault — rather than escaping them into another string: an
escape scheme must stay injective and order-preserving, and range scans silently
break when it is not. A range query needs `ORDER BY pkey`: without it SQL
returns rows in whatever order the plan produces.

### Schema migrations

A store whose schema changes implements `migrate.Versioned`
(`platform/view/services/storage/driver/sql/common/migrate`) and adds a new
`Step` for every change; the driver constructors run pending steps through
`migrate.CreateSchema`. Every FSC store is versioned; its step 1 creates the
tables as `CreateSchema` does. Never edit, reorder or remove a released step,
including the body of its `Go` function, and keep every step readable by
binaries that lack it unless it is a contract step (`Step.Contract`). A table
shared by several stores has one owning store that lists its steps. A step that
rewrites existing data, such as a backfill or a key conversion, comes with a
test that checks the rewritten values; the fixture tests only check that the
rows they wrote still read back. Do not add new schema probes to `CreateSchema`.
See
[`docs/platform/view/services/db-driver.md`](../platform/view/services/db-driver.md#schema-versions).

## Identity management

- An identity is a container for lower-level identity types: X509, ECDSA,
  ML-DSA, Idemix.
- FSC nodes can act as Fabric endorsers when given the proper key material.
- Identity providers are registered via DI.
- HSM key material is supported through PKCS#11 (`github.com/miekg/pkcs11`).

See [`docs/platform/view/security-model.md`](../platform/view/security-model.md)
for the trust and identity model.

## Configuration

- One `core.yaml` per node.
- `fsc` section → view platform; `fabric` section → Fabric.
- Detailed examples: [`docs/configuration.md`](../configuration.md).
- `docs/configuration.md` is pinned by reference tests built on
  [`internal/view/services/config/configtest`](../../internal/view/services/config/configtest):
  each platform's `TestReferenceConfiguration` (`platform/view/services/config`,
  `internal/fabric/core/generic/config`,
  `internal/chaguar/core/committer/config`) claims its sections, strictly
  decoding the ones read into a struct and listing the keys read one at a time;
  `TestReferenceResolvers` (`internal/view/services/endpoint`) checks
  `fsc.endpoint.resolvers`. A documented key that no test claims fails, and
  `TestReferenceSectionsOwned` (in the same `configtest` package) fails on a
  top-level section with no owning test. Adding, renaming or removing a key
  means updating the document and the reference test of the component that
  reads it.

## Security

- TLS is configurable for all network communication.
- View sessions verify peer identity; endorsement policies are validated.
- An identity named inside a message is not authenticated, and the sig service
  verifies a signature by any well-formed key. Check such an identity against
  the parties the protocol expects before trusting its signature; see
  [Signatures by an identity named in a message](../platform/view/programming-model.md#signatures-by-an-identity-named-in-a-message).
- Keep endorser/HSM key material out of application views.
- The view API's HTTP binding ignores unknown JSON fields, as gRPC ignores
  unknown protobuf fields, so an older node accepts a message with a field it
  does not know and does not honor it. Never add a field with security meaning
  (an audience, a target node, a signature algorithm) to an existing view-API
  message; add a new command type, which an older server rejects with
  `ErrCommandNotRecognized`.
- FSC's wire and API protos (the files `buf.yaml` includes) only gain fields, so
  a node reads the messages of the release before it. `make buf-breaking` (CI:
  `buf.yml`) compares them against the latest release tag with buf's `FILE`
  rules. A new FSC proto belongs under a path `buf.yaml` includes.
- A new message FSC nodes send each other or store is protobuf in a versioned
  proto package (for example `fsc.fabric.v1` in `platform/fabric/protos`), not
  JSON of a Go struct, so `buf breaking` checks its evolution. Marshal bytes
  that are stored or compared with `proto.MarshalOptions{Deterministic: true}`.
