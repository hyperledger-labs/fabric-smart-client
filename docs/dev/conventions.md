# Conventions

## Code organization

- **Platform-specific code** → `platform/<platform-name>/`, in the package kind
  [What goes in which package](architecture.md#what-goes-in-which-package)
  names: the platform package, `driver/`, `services/<name>/` or `sdk/`
- **Integration tests** → `integration/<platform-name>/<test-name>/`
- **Libraries that import no platform code** → `pkg/` (for example
  `pkg/errors/`). Packages under `pkg/` import nothing from `internal/`, test
  files included, so that each stands on its own and could move to a module of
  its own. A helper that both a `pkg/` package and FSC tooling need is
  therefore exported from `pkg/`. `internal/layout` checks the rule.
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
protoc-gen-go copies the comment above a `.proto` file's `syntax` line into
the generated Go code, so every `.proto` file starts with the same header.

`make checks` enforces the header in hand-written and generated files:
golangci-lint's `goheader` checks that the header comment of a hand-written Go
file carries the SPDX line, and `make license-headers` fails on any Go or
`.proto` file that git does not ignore, generated or not, that has no SPDX line
anywhere in it. CI runs `make license-headers` on every pull request.

## Error handling

Use `github.com/hyperledger-labs/fabric-smart-client/pkg/errors`. Do
**not** build or wrap errors with `fmt.Errorf` (downstream projects such as
Panurus enforce this too).

Permitted constructors: `errors.New`, `errors.Errorf`, `errors.Wrap`,
`errors.Wrapf`, `errors.WithMessage`, `errors.WithMessagef`, `errors.Join`.

- Wrap with context: `errors.Wrapf(err, "context: %s", detail)`
- Combine multiple errors: `errors.Join(...)`
- Handle errors explicitly; don't discard them with the blank identifier.

## Godoc

Give every exported function, type, struct field, and package a Godoc comment.
Keep documentation short, precise, and behavior-focused. The revive `exported`
rule reports an exported top-level identifier or method without a doc comment in
every package outside `internal/`, `integration/` and `examples/`. It does not
check package comments, struct fields or interface methods.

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

An exported interface of a public package never gains a method. Adding one
breaks code outside FSC that implements it, so a patch cannot do it, and from
v1.0.0 on no release of the same major version can (see
[The Go API of a patch](releasing.md#the-go-api-of-a-patch) and
[The Go API from v1.0.0 on](releasing.md#the-go-api-from-v100-on)). A new
capability comes as an optional interface that an implementation may also
satisfy, as `view.VersionedSession` adds `Version` to a `view.Session`, or as a
struct field.

An interface that FSC implements and applications only call, such as
`view.Context` or the `driver.Registry` of `platform/view/driver`, may be the
exception. Its doc ends with this paragraph, before any directive:

```go
// Implemented by FSC only; methods may be added in minor releases.
```

Such an interface may gain methods in a minor release, so a test double of it
outside FSC embeds the interface or is regenerated when the interface changes.
`TestOptOutInterfaces` in `internal/layout` compares the marked interfaces with
[`internal/layout/testdata/opt-out-interfaces.txt`](../../internal/layout/testdata/opt-out-interfaces.txt),
and the API check of `scripts/release` accepts methods added to the interfaces
that file lists. Never mark an interface that code outside FSC implements: a
storage or KMS driver contract, an extension point or a callback. In
`platform/fabric/driver`, which only the Fabric and Chaguar platforms implement,
every interface is marked except the extension points `FinalityListener`,
`Processor` and `VerifierProvider`.

An interface whose implementations are all in its own package, such as
`pkg/lazy.Provider`, can instead get an unexported method: code outside the
package cannot implement it, so methods can be added without a break.

## Naming

### Services

A service is a node-wide component whose state lives as long as the node. Its
package exports a `Service` type and a `GetService(sp view.ServiceProvider)`
function that returns it, as `endpoint.Service` and `endpoint.GetService` do.
A component that is a provider or a manager instead names its accessor after
that type, as `tracing.GetProvider` and `viewservice.GetManager` do.

The Fabric and Chaguar platforms also call a component of one network or one
channel a service, such as `fabric.NetworkService`, `fabric.ConfigService` and
`queryservice.QueryService`. It is reached through the network or channel it
belongs to: `fabric.GetFabricNetworkService(sp, network)` returns the
`NetworkService` of a network, whose `ConfigService()` returns its
configuration, and `queryservice.GetQueryService(sp, network)` returns the
query service of a network, which all its channels share.

### Providers and factories

An `XProvider` hands out the X of a key and returns the same instance on every
call after the first, as `pkg/lazy.Provider` does.
`fabric.NetworkServiceProvider`, `queryservice.Provider` and
`state.VaultProvider` work this way. An `XFactory` makes a new X on every call
through its method `NewX`, as `comm/driver.HostFactory.NewHost` does,
and a factory of several kinds has one `NewX` per kind. An implementation of
a contract keeps the contract's method names, as
`endorser.FinalityViewFactory.NewView` does. A method named `NewX` always
returns a new X. A factory type exists only where callers need it as a seam,
such as a contract with several implementations; otherwise a `NewX` function
is enough.

Three kinds of provider keep the name without returning the same instance:

- The identity and verifier providers, `driver.IdentityProvider`,
  `driver.VerifierProvider` and the x509 and idemix MSP providers, keep the
  names identity management uses for them. An idemix provider returns a new
  pseudonym on every call.
- The configuration providers of the Fabric and Chaguar drivers read the
  configuration as it is at the moment of the call, and build the configuration
  of a network anew each time. The MSP provider of a Fabric channel returns the
  MSP manager of the channel configuration in force.
- The gRPC client providers of Chaguar dial the connections of a network once
  and pick one of them on every call, so that a caller moves to another
  committer when one fails.

### Library names

A type modelled on a library keeps the library's name, as `metrics.Provider`
and `tracing.Provider` do.

### Constructors

A constructor is named `NewX`, and a variant that panics instead of returning
an error is named `MustX`. Code copied from Hyperledger Fabric, or written
after it, keeps Fabric's names:

- the protobuf helpers, which follow Fabric's `protoutil`, such as
  `protoutil.MarshalOrPanic` and `fabric.CreateEnvelope`;
- the MSP implementation, the channel configuration and its capability
  providers;
- the composite-key functions, which follow Fabric's chaincode shim, such as
  `fabric.CreateRangeKeysForPartialCompositeKey`.

### Options

An option of the exported API outside tests is a `func(*xOptions) error` over
an unexported `xOptions` struct, and a function `WithY` builds each one, as
`fabric.TransactionOption` and `state.ServiceOption` show. The exception is an
option that code outside FSC reads because it implements a contract:
implementations of `view.Context` read `view.RunViewOptions`, and
implementations of `driver.RWSet` read `driver.GetStateOpt`. Test helpers and
internal packages may use a plain `func(*x)`.

### Implementations selected by configuration

An implementation that configuration selects is a named entry in the SDK's dig
group for its kind, such as `DBDriverEntry`, `KMSDriverEntry` and
`HostProviderEntry`, and the entry is named by the configuration value that
selects it. Two entries of one name in a group fail the node at startup.
`sdk.HostProvider` keeps its name, although it is such an entry and not a
provider.

A package-level `RegisterX` registry holds only values that must exist before
the SDK is built, such as `fabricpb.RegisterTransactionFormat`, and it panics on
a duplicate.

### Protobuf packages

The generated protobuf code of the root module lives in packages named
`<name>pb`, such as `fabricpb`, `chaguarpb`, `viewservicepb`, `preamblepb`
and `testpb`. The integration test infrastructure is not covered by this
rule.

### Import names

This rule and the next one cover `platform/view`, `platform/fabric`,
`platform/chaguar`, `internal/view`, `internal/fabric` and `internal/chaguar`.
Elsewhere, such as in `node/`, `pkg/`, nwo and the examples, they apply to the
code a change touches, so those trees follow them as they are edited. They are
conventions for review; no linter checks them.

- Import a package under its own name. Rename an import only when its name
  clashes with another import or with the file's package; then name the alias
  as below, and give one package the same alias in every file. Never rename a
  standard library package, except `stderrors` for `errors`, `sqldriver` for
  `database/sql/driver` and `crand` for `crypto/rand` next to `math/rand`.
- On a clash, the package of the file's own platform keeps its name, and the
  other takes its platform's prefix: `f` Fabric, `v` view, `c` Chaguar
  (including `github.com/Chaguar/common`). In a Fabric file,
  `platform/view/driver` is `vdriver`; in a Chaguar file,
  `internal/fabric/network` is `fnetwork`. The storage drivers are `fstore`
  (Fabric) and `vstore` (view). Two clashing packages of the same platform
  each take an alias that says which one it is: `channelconfig` and
  `committerconfig`, `finalityapi` and `finalityimpl`, and `isqlstore` for the
  internal view store.
- Some packages always carry their alias, clash or not. The Fabric protos carry
  Fabric's aliases: `cb` for common, `pb` for peer, `ab` for orderer, `msppb`
  for msp. In a Chaguar file, where Chaguar's own `msppb` keeps its name, the
  Fabric one is `fmsppb`. The shared fakes are `vmock` for
  `internal/view/mock`, `fdrivermock` for `internal/fabric/mock` and `cmock`
  for `internal/chaguar/mock`. Any other fake is imported as `mock`, or, where
  a test wants to say whose fake it is, as the name or alias of the faked
  package plus `mock`: `transactionmock`, `finalitymock`, `iviewservicemock`.
- A variable never shadows an imported package; rename the variable.

### Values, fields and receivers

- A name never claims a different kind than its value has. A `ClientProvider`
  is `clientProvider`, `clients` or `cp`, never `clientFactory` or
  `peerService`. A short name without a kind word (`cfg`, `nw`) is fine in a
  small scope. Struct fields and parameters of exported functions use the
  type's name. Where the type name says nothing, as with `delivery.Services`,
  the name says what the value provides: `peerClients`.
- The Fabric network service is `fns`, also where a type still spells it
  `FSN`. In package `fns`, or where `fns` would shadow the package, it is `nw`.
- A receiver is one or two letters taken from its type, the same in every
  method: `n` for `Network`, `l` for `Ledger`.
- Exceptions: a field whose plain name would clash with a method of its struct
  keeps its suffix, such as `network.Channel.VaultService` next to `Vault()`.
  Code copied from Fabric keeps Fabric's names (see
  [Constructors](#constructors)).

## Parameters

This rule and the next one cover the exported functions and interface methods
of every public package, on every platform. Internal packages, test helpers and
code that keeps Fabric's shape are not covered. `TestPublicParameters` in
`internal/layout` checks the public packages of the root module and of the
libp2p host module, matching an allowed pair by its exact parameter names.
[`internal/layout/testdata/parameter-exceptions.txt`](../../internal/layout/testdata/parameter-exceptions.txt)
lists the signatures excused from it: one-off pairs that read as a phrase
(`WithProtocol(component, name)`), compare symmetrically
(`IsBoundTo(a, b)`) or follow the standard library (`errors.Is`), where an
allowed pair would also excuse every later function with the same names. The
list may only shrink.

- Two adjacent parameters of one type are fine only when their names make the
  order obvious and the pair has the same order everywhere in FSC: namespace
  before key, network before channel, channel before namespace, chaincode
  before function, message before signature, certificate before key, a string
  before its replacement, long-term identity before ephemeral, start before
  end, block number before transaction number, and an identity before data
  from or about it (`Info(raw, auditInfo)`). Other pairs go
  into a struct with named fields, as `driver.TransactionSpec` of
  `platform/fabric/driver` holds a nonce next to a creator, and a transaction
  ID next to a channel.
- Three or more adjacent parameters of one type go into a struct with named
  fields, such as `driver.ProposalSpec`, which holds a chaincode, its version
  and a function. Values that belong together are passed as the struct that
  holds them.
- Two types count as one when a value of either can be passed for the other: a
  defined type and its underlying type when one of them is unnamed
  (`view.Identity` and `[]byte`), and an alias and the type it names
  (`driver.TxID` and `string`). Parameters whose types are not assignable to
  each other can't be swapped, so the number of parameters has no limit. A
  context stays the first parameter (see [Contexts](#contexts)).
- A `bool` parameter is fine only as the sole parameter of a setter whose name
  says what it sets. Elsewhere use a named type with constants, or a field of
  an options struct, such as `ListenerManagerConfig.Sequential`.
- A struct that replaces parameters documents what its zero values mean, so a
  field can be added later without a break.

## Results

- An exported function or method of a public package returns an exported type
  or interface, never an unexported type. revive's `unexported-return` checks
  this everywhere except the files that `.golangci.yml` lists, all of them
  under `internal/`, `integration/` and the libp2p host.
- A view whose only exported method is `Call` is returned as `view.View`, as
  `endorser.NewFinalityView` does. A view or stream with more exported methods
  is an exported type named after its constructor without `New`, its methods
  return that type, and its godoc says to create it with the constructor:
  `chaincode.QueryView`, `state.OutputStream`.
- An exported type that changes its name leaves no type alias under the old
  name.
- A consume-only interface whose implementations all live in its own package
  can carry an unexported method (see
  [Exported interfaces](#exported-interfaces)), as `lazy.Provider` does.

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

`make lint` enforces the `context.Background()` part of the first rule:
`forbidigo` rejects `context.Background()` and `context.TODO()` in `internal/`,
`node/`, `pkg/` and `platform/` outside tests and test kits. The few uses with
no caller to take a context from, such as a stream a remote peer opens, carry a
`//nolint:forbidigo` comment that names the reason.

A `Stop` that waits, for goroutines, in-flight requests or a flush, and that
applications implement or replace takes a context, and its deadline bounds the
wait. A `Close()` that implements `io.Closer`, such as a storage driver's,
keeps its signature.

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
  `errors.Wrap` or `errors.Wrapf` from `pkg/errors`. Keep the line where
  it reports a different event than the error, or where nobody else would log
  the failure (a goroutine, a callback whose error is dropped, a handler, a
  caller that recovers silently); in that second case, add a short comment
  saying why.
- OpenTelemetry for traces and metrics; OTLP setup lives in
  `platform/view/services/tracing`.
- Jaeger (tracing) and Prometheus (metrics) are the typical backends.
- A package's logger name derives from its path through `logging.LoggerName`,
  and its metric and tracer namespace through `metrics.Namespace` of
  `platform/view/services/metrics`. `TestDerivedNames` lists them, so a package
  move keeps them with a default replacer or lists the rename in the upgrade
  guide.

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
`fabric-db-drivers` group (Fabric stores), by name; two drivers of one name in
a group fail the node at startup:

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
(`platform/view/services/storage/sqlstore/migrate`) and adds a new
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
- `fsc` section → view platform, except the store keys `fsc.endorsetx`,
  `fsc.metadata` and `fsc.envelope` → Fabric; `fabric` section → Fabric.
- Detailed examples: [`docs/configuration.md`](../configuration.md).
- `docs/configuration.md` is pinned by reference tests built on
  [`internal/view/config/configtest`](../../internal/view/config/configtest):
  each platform's `TestReferenceConfiguration` (`platform/view/services/config`,
  `internal/fabric/config`,
  `internal/chaguar/committer/config`) claims its sections, strictly
  decoding the ones read into a struct and listing the keys read one at a time;
  `TestReferenceResolvers` (`internal/view/endpoint`) checks
  `fsc.endpoint.resolvers`, and the Fabric test checks the Fabric store keys
  under `fsc`. A documented key that no test claims fails, and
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
  proto package (for example `fsc.fabric.v1` in `internal/fabric/fabricpb`),
  not JSON of a Go struct, so `buf breaking` checks its evolution. Marshal bytes
  that are stored or compared with `proto.MarshalOptions{Deterministic: true}`.
