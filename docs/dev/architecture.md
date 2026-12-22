# Architecture and dependency injection

## Platform layers

```text
platform/
├── view/      # Base, imports no other platform: P2P comm, views, identity, storage, metrics
├── fabric/    # Fabric integration: chaincode, endorsement, vault, RWSet
└── chaguar/   # Chaguar driver behind platform/fabric, and the services only Chaguar has
```

Each platform has an `sdk/sdk.go` whose `Module` wires its services with
[uber/dig](https://github.com/uber-go/dig). A node composes the modules it
needs, the view module first, then Fabric, then Chaguar, then the
application's own ([Modules and the SDK](#modules-and-the-sdk)).

A platform depends on the platforms below it, never on those built on it: no
package under `platform/fabric/` imports `platform/chaguar/`. Where Fabric code
needs per-platform behavior, the platform built on it registers it. The
transaction formats are an example: `internal/fabric/fabricpb` defines the
`TransactionEnvelope` and the Fabric format, and `internal/chaguar/chaguarpb`
registers the Chaguar format with `RegisterTransactionFormat` in an `init`
function. Chaguar has no `driver/` package, because its contracts with the
platform are those of `platform/fabric/driver`; its service interfaces sit in
`services/<name>`, as `viewservice.Manager` does.

### What goes in which package

Each package of a platform, apart from its protobuf packages (`<name>pb`), is
one of four kinds, and its path says which:

- **The platform package**, `platform/<platform>`, is the API an application
  programs against: views, sessions, contexts and identities in
  `platform/view`; networks, channels, vaults and transactions in
  `platform/fabric`.
- **The driver package**, `platform/<platform>/driver`, holds the platform's
  contracts: the interfaces between the platform and what plugs into it, and
  between platforms, the data types they exchange with those types' own
  methods, and the error sentinels the contracts document. It holds no service
  and no node state. `platform/view/driver` holds the
  configuration, signer, service registry, event, module and SDK contracts and
  the generic `NamedDriver` that the platforms collect their drivers as;
  `platform/fabric/driver` holds the Fabric contracts and the ledger contracts
  that Fabric and Chaguar share. A subsystem with pluggable implementations of
  its own keeps its contracts next to them in `services/<name>/driver`, as the
  P2P host does in `platform/view/services/comm/driver`, the KMS in
  `platform/view/services/id/kms/driver`, and storage in
  `platform/view/services/storage/driver`, which also holds the `NamedDriver`
  alias and the `PersistenceType` that store drivers are selected by, and the
  key, value and transaction types that stores are keyed by. The
  storage drivers themselves are in `storage/memory`, `storage/multiplexed`
  and `storage/sqlstore`. Code outside FSC may implement the interfaces of a
  driver package, so they never gain methods. An interface that FSC implements
  and applications only call, such as `driver.Registry` or most of
  `platform/fabric/driver`, says so in its doc and may (see
  [Exported interfaces](conventions.md#exported-interfaces)). A driver package
  imports only `pkg/`, platform packages and other driver packages, so its
  contracts name no service. Two service packages are the exception:
  `platform/fabric/driver` imports `platform/view/services/grpcconn` for the
  connection settings it exchanges, and `platform/view/services/comm/driver`
  imports the preamble messages of `comm/preamble/preamblepb`.
- **A service**, `platform/<platform>/services/<name>`, is a component with
  node-lifetime state that the SDK builds once per node and that others look
  up: configuration, endpoints, signers, identities, the view manager. Its
  package holds the service's public API: its type or interface, its
  configuration, a `GetX(sp)` accessor, and a constructor if applications build
  it. An implementation applications never use is under root
  `internal/<platform>`, flat, one directory per component rather than one
  per service (see
  [The Fabric family's implementation](#the-fabric-familys-implementation)
  and [The view implementation](#the-view-implementation)).
  Something stateless is not a service: a new contract goes to the driver
  package, a new helper to `pkg/` or `internal/`. Some libraries that are not
  node-wide services are public under `services/`, among them
  `platform/view/services/grpcconn`, which builds gRPC clients and servers,
  `comm/preamble`, `comm/session`, `metrics/connstate`, `metrics/disabled`,
  `storage/sqlstore/migrate` and `viewservice/client`.
- **The SDK package**, `platform/<platform>/sdk`, is wiring only: the platform's
  `Module` and its phases, its dig registrations, and the entry types of
  extension points. The contracts, `driver.Module` and `driver.SDK`, are in
  `platform/view/driver`. A constructor or configuration parser lives with the
  service it builds.

![The package kinds of one platform. The application programs against the API
package platform/&lt;platform&gt;, implements plug-ins against the contracts in
driver/, and installs the Module of sdk/. The API uses the contracts in driver/;
sdk/ wires the services in services/&lt;name&gt; (service API, GetX(sp)) and the
implementation in internal/&lt;platform&gt;/&lt;component&gt;, which is not
importable outside FSC and implements the services and the contracts. driver/
imports pkg/, platform and driver packages, with two exceptions named in the
text](../imgs/package-kinds.svg)

No public package of the root module or of a module released with it contains
mocks or fakes. The fake of a public contract is generated once into its
platform's `internal/<platform>/mock`, and the fake of an internal interface
goes there too when tests across the platform share it; [Mocks and
fakes](mocks.md#declaring-a-mock) gives the defaults and the other cases.

## Module layout

The root module is split into layers, lowest first:

| Layer     | Directories                                               |
| --------- | --------------------------------------------------------- |
| `pkg`     | `pkg/`, and `internal/` except the rows below             |
| `view`    | `platform/view/`, `internal/view/`                        |
| `fabric`  | `platform/fabric/`, `internal/fabric/`                    |
| `chaguar` | `platform/chaguar/`, `internal/chaguar/`                  |
| `node`    | `node/`, `internal/layout/`, `scripts/`                   |

A package imports packages of its own layer and of the layers below it, never
of a layer above; test files count. A package under `internal/view`,
`internal/fabric` or `internal/chaguar` takes the layer of its platform, so
`internal/fabric/committer` is in the `fabric` layer. `internal/layout` checks
the layout of every layer, so it is in the top one.

### The Fabric family's implementation

`internal/fabric` and `internal/chaguar` hold the implementation behind
`platform/fabric` and `platform/chaguar`: flat, one directory per component.

`internal/fabric` groups into:

- **Network and its services**: `network` (the channel and its factory, and the
  finality that waits for a transaction's commit), `fns` (the per-network
  configuration and the network service provider), `config`, `endpoint` (peer
  and orderer address resolution), `delivery` (the block delivery client),
  `discovery` (Fabric service discovery), `ordering` (the CFT and BFT ordering
  clients), `peerclient` (the gRPC connection to a peer), `committer` (applies
  delivered blocks to the vault), `chaincode` (chaincode invocation and
  discovery), `membership`, `metrics`.
- **Identity and MSP**: `identity`, `msp`.
- **Storage**: `storage` (the endorser transaction, envelope and metadata
  stores, with `storage/driver`, `storage/memory`, `storage/multiplexed`,
  `storage/schema` and `storage/sqlstore` as its pluggable backends),
  `vault` and `storage/vault` (the Fabric vault's key-value state),
  `state/vault` (the vault behind `platform/fabric/services/state`),
  `ledger` and `ledger/kvledger` (the Fabric ledger reader).
- **Protocol helpers**: `fabricpb` (the transaction protobuf format),
  `transaction`, `rwset`, `txopts`, `protoutil`, `deferred`, `rejection`
  (the kinds of security check a transaction can fail).

`internal/chaguar` builds on `internal/fabric`: `channel` and `membership`
adapt the Fabric network and membership to the Chaguar wire protocol;
`transaction`, `vault` and `finality` adapt the Fabric transaction, vault
and finality the same way; `committer` (with `committer/config` and
`committer/queryservice`) is the Chaguar committer, which the Fabric family
has no equivalent of; `network` is the Chaguar network driver;
`chaguarpb` registers the Chaguar transaction format with `fabricpb`.

### The view implementation

`internal/view` holds the implementation behind `platform/view`, flat in the
same way: one directory per component, `internal/view/<name>`, without the
`services` level of the public packages. `comm` is the P2P node and its
websocket host, `viewservice` is the view manager and its contexts with the
gRPC, P2P and web front ends of the view service, and `storage` holds the SQL
implementation of the view stores. `config`, `endpoint`, `id`, `sig` and `web`
hold what applications do not use of the public package with the same name,
and `events` holds the event bus behind the event contracts of
`platform/view/driver`. `lookup` gets a service from a `view.ServiceProvider` by
its type. `certreload` reloads the TLS certificates of the gRPC and web
listeners, `tlsconfig` turns the `tls` blocks of the configuration into
`grpcconn.SecureOptions`, `opsconfig` resolves the listener and the
client-certificate requirement of the operations endpoints (`fsc.metrics`),
`connstatetest` records connection states in tests, and `mock` holds fakes of
public contracts.

A new platform follows the same rule: its implementation goes under root
`internal/<platform>`, flat, as its own layer in the table above.

The public packages of the module are every package outside an `internal/`
directory, except `main` packages and test helpers: packages whose last path
element is `mock`, `mocks`, `fake`, `fakes`, `testing`, `testpb` or `testdata`,
or the parent's name followed by `test`, as in `sdk/sdktest`. Each
public package is part of the module's API, so a new package goes under
`internal/` unless applications are meant to import it.

The tests in `internal/layout` check both rules. `testdata/public.txt` lists the
public packages, and `testdata/layering-exceptions.txt` lists the imports that
break the layering today; that list only shrinks. After adding, moving or
removing a package, or removing an import listed there, run:

```bash
go test ./internal/layout -update
```

It rewrites `public.txt`, so the change to the API shows in review, and drops
the exceptions that no longer hold. It never adds an exception: a new import
against the layering fails the test.

Go applies its `internal` rule to import paths, not to modules: any package
whose path starts with `github.com/hyperledger-labs/fabric-smart-client/` may
import the root module's `internal/` packages. The `integration` and `examples`
modules do. Two more tests in `internal/layout` keep `internal/` out of what
applications see:

- `TestPublicAPIExposesNoInternalType` fails when an exported identifier of a
  public package names an internal type in its signature, its fields or a type
  it embeds. An application could receive such a value but not name its type.
- `TestReleasedModulesImportNoInternal` fails when the libp2p host or the
  chaincode query module imports a root `internal/` package. Both are released
  and imported by applications, and an internal package carries no
  compatibility promise, so such an import breaks as soon as the application
  pins a different root version.

`TestProductionCodeImportsNoTestCode` fails when a non-test file outside a
test-helper package imports test code, which would then ship in every binary
that links the package. A public package keeps its test helpers in a
test-helper package, as `sdk/sdktest`; the rule and its `internal/` exemption
are in [Shared test helpers](testing.md#shared-test-helpers).

A binary links exactly one FSC major version. Logging, metrics, tracing and the
protobuf registry are process-wide, and two major versions would register the
same protobuf names twice. Nodes of different versions agree on the wire through
the [stream preamble](../platform/view/services/comm/readme.md#stream-preamble),
where each component announces the range of versions it speaks, independent of
the module version.

## Modules and the SDK

All services are registered and resolved through the DI container, the
`*dig.Container` that every module of a node shares. Each platform is a
`driver.Module` (`platform/view/driver`): it implements `Install` and any of
the phase interfaces `Initializer`, `Starter`, `PostStarter` and `Stopper`.
`sdk.Compose` (`platform/view/sdk`) builds the SDK a node installs from a flat
list of modules, the module the others build on first:

```go
n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{}, &my.Module{}))
```

A module does not declare the modules it needs below it; the caller lists
them. A module keeps state between the phases, so each SDK gets its own module
values. `sdk.Wrap(parent, m)` puts one module on top of an SDK that someone
else built, such as a hand-written SDK; `Compose(r, a, b)` is
`Wrap(Wrap(NewBase(dig.New(), r), a), b)`. The SDK runs the phases in this
order:

| Phase | Allowed | Order |
| --- | --- | --- |
| `Install(c, cfg)` | `Provide`, `Decorate`; never `Invoke` | top-down |
| `Init(ctx, c)` | `Invoke`: build services, open stores, load identities, fill the registry; no listening or serving; the stores it opens may keep connections and goroutines | bottom-up |
| `Start(ctx, c)` | listen, connect, start goroutines | top-down |
| `PostStart(ctx, c)` | after every `Start` | bottom-up |
| `Stop(ctx)` | stop the module's own components, waiting for them until `ctx` is done | top-down |

Every module installs before any initializes, so a decoration is in place
before anything is built. `Install` takes the configuration because modules
choose their providers by it: the Fabric and Chaguar modules provide nothing
when `fabric.enabled` is off.

```go
type Module struct{}

func (Module) Install(c *dig.Container, _ driver.ConfigService) error {
    return errors.Join(
        c.Provide(NewService),
        c.Provide(NewDriver, dig.Group("drivers")),
        c.Provide(NewProvider, dig.As(new(Interface))),
    )
}

func (Module) Init(_ context.Context, c *dig.Container) error {
    return viewsdk.Register[*Service](c)
}

func (Module) Start(ctx context.Context, c *dig.Container) error {
    return c.Invoke(func(svc *Service) error { return svc.Start(ctx) })
}
```

A hand-written SDK that embeds another `driver.SDK` and forwards each method is
still supported. It reaches the container and the configuration through
`Container()` and `ConfigService()`, provides before calling the embedded
SDK's `Install`, and invokes after it.

- Use `dig.In` structs to inject multiple dependencies; `dig.Group(...)` for
  collections (e.g. storage drivers register into `viewsdk.DBDriversGroup`;
  [Extension points](../platform/sdk.md#extension-points) lists the groups).
- Dependencies are resolved automatically via constructor injection.
- `Provide` only records a constructor. dig calls it the first time something
  resolves its type: an `Invoke`, the resolution of a constructor that
  depends on it, or `viewsdk.Register[T]`, which adds the service to the
  registry that views read with `GetService`.

**A service built under the `Init` context.** A constructor provided in
`Install` takes no context, so it must not open a store or do other I/O. A
module builds such a service in its `Init`, under `ctx`, and provides the
result with a constructor that returns it, so the services that depend on it
resolve it as any other. The view module opens the KVS and the binding,
signer info and audit info stores and builds the tracer providers this way,
before it builds anything else; the Fabric module opens its endorse tx,
metadata and envelope stores before it opens the networks. Modules initialize
bottom-up, so every module above finds them in its own `Init` and `Start`. A
service that fails to build is provided with its error, so whatever needs it
fails with that error. Provide the result after the `Invoke` that built it,
not inside it: a dry-run container, such as `sdktest.DryRunWiring` uses, calls
no invoked function.

```go
func (Module) Init(ctx context.Context, c *dig.Container) error {
	var (
		s   *Store
		err error
	)
	if ierr := c.Invoke(func(cfg driver.ConfigService) {
		s, err = OpenStore(ctx, cfg)
	}); ierr != nil {
		return ierr
	}
	return c.Provide(func() (*Store, error) { return s, err })
}
```

**The services views can rely on.** Views get services from their context, which
looks them up in the registry. The platform SDKs register these, and a view may
rely on them on any node that runs the SDK:

- view SDK: `*config.Service`, `driver.ConfigService`, `*endpoint.Service`,
  `*id.Service`, `*kvs.KVS`, `metrics.Provider`, `*security.Rejections`,
  `*sig.Service`, `tracing.Provider`, `viewservice.IdentityProvider`,
  `viewservice.Manager`, `*viewservice.Registry`.
- Fabric SDK: `*fabric.NetworkServiceProvider`, `state.VaultProvider`.
- Chaguar SDK: `finality.ManagerProvider`, `queryservice.Provider`,
  `*ledger.Provider`, `state.Certifier`.

The Fabric module builds on the view module and the Chaguar module on the
Fabric module, so a node with the Chaguar SDK also has the services listed
before it. An application SDK
registers only the services its own views need.

The registry finds a service by assignability: a lookup of an interface type
returns any registered service that implements it. Registering an interface type
such as `viewservice.IdentityProvider` adds no lookup that `*id.Service` does
not already answer; it names the interface views may rely on.

`TestRegisteredServices` in `internal/layout` compares every `viewsdk.Register`
call under `platform/` with
[`internal/layout/testdata/registered-services.txt`](../../internal/layout/testdata/registered-services.txt),
so adding or dropping a registration shows in review. Regenerate the file with
`go test ./internal/layout -update`. `TestRegisteredServicesArePublic` checks
that every registered type is exported and declared in a public package, since a
view cannot name any other type.

**A service that connects at start.** Some services can only be built by
talking to another system: they dial a node, read a remote configuration or
check a chain ID. Do not resolve such a service in `Install` or `Init`. Build
it in the module's `Start` and register it there:

```go
func (m *Module) Start(ctx context.Context, c *dig.Container) error {
    return c.Invoke(func(cfg driver.ConfigService, r driver.Registry) error {
        var sc Config
        if err := cfg.UnmarshalKey("mysvc", &sc); err != nil {
            return err
        }
        svc, err := NewService(ctx, sc) // dials the external system
        if err != nil {
            return err // the node does not start
        }
        return r.RegisterService(svc)
    })
}
```

Modules start top-down, so this runs before the view module's `Start`, which
starts the comm layer and the servers: a responder or a view-API call cannot
run before the service is registered, as in the EVM IOU example
(`examples/evmiou/iou/sdk.go`). An SDK installed with its own `InstallSDK`
call, instead of composed with the view module, starts after the servers are
up and cannot close this window.

Work that needs the services of the modules below, such as looking up a
Fabric network, goes in `Init` or later: every module has installed by then.
The Fabric module opens every configured channel in its `Init`, under the
`Init` context: it opens the channel's stores and replays its configuration,
and starts nothing. A module above it therefore finds the channels open in its
own `Init` and `Start`, and configures them there before blocks arrive, for
example with `ProcessNamespace` on a channel's committer. Work that needs the
networks running goes in `PostStart`, because the Fabric module starts
delivery and the committer in its `PostStart`, which runs before the
`PostStart` of the modules above it. A view that runs before that work is done
must cope without it.

## Lifecycle and shutdown

`node.Node` runs `Install`, then `Start(ctx)`, then `PostStart(ctx)` on every
SDK, in install order; each SDK runs its modules' phases in the order above.
`Node.Stop` reverses that
([shutdown.md](../platform/view/services/shutdown.md)):

1. It calls `Drain(ctx)` on the `driver.Drainer` (`platform/view/driver`) in
   the node's registry, bounded by `fsc.shutdown.drainTimeout`. The view
   module registers the view manager,
   which refuses new work and waits for running views; at the timeout it
   cancels the views the node initiated that still run.
2. It cancels the `ctx` passed to `Start`.
3. It calls `Stop(ctx)` on every SDK in reverse install order, with one context
   that ends at `fsc.shutdown.teardownTimeout`.

The `ctx` passed to `Node.Stop` bounds both waits. When it is done, the drain
ends and each module stops without waiting for its in-flight work, but still
closes its listeners. A `Stop` that waits for its components selects on
`ctx.Done()`.

Modules stop top-down, so what a module uses (the KVS, comm, the servers of the
view module) is still running while it stops. Do not tear down in a
`ctx.Done()` goroutine: nothing orders it against the other modules. The drain
needs nothing from a module; `Drain` is not part of `driver.SDK`, so hand-written
SDKs need not pass it through.

## Listeners and view transports

The view SDK (`platform/view/sdk`) owns the `fsc.grpc.enabled`,
`fsc.web.enabled` and `fsc.view.remote.enabled` flags: a disabled listener is
never built, and with the remote view API disabled no backend is mounted. The
remote view API is mounted by backends, one per transport;
`fsc.view.remote.backends` lists the ones to mount, in order. The listeners and
the backends are internal to the view module: an application configures them
through `fsc.grpc`, `fsc.web` and `fsc.view.remote`.

The picture shows where a node can be extended or configured on that path and
on the P2P side; [The View SDK](../platform/view/view-sdk.md) shows the
services behind them. Every backend hands its commands to a drain gate, which
refuses them with `Unavailable` while the node drains (see
[Shutdown](../platform/view/services/shutdown.md)), and then to the view
service, which runs the policy checkers before the view manager runs the view.

![A client reaches the gRPC listener (fsc.grpc) and the web listener (fsc.web).
Both feed the remote view backends, grpc and web, that fsc.view.remote.backends
lists. The backends pass commands to the drain gate, which refuses them while
the node drains, then to the view service, which calls Check on the policy
checkers (the signature and client check, then PolicyCheckersGroup) and hands
the command to the view manager. The web listener also serves /healthz and
/readyz; /readyz waits for, in order, draining, migrating, grpc server stopped,
ReadinessGatesGroup and connection state. /metrics and /logspec are on the web
listener unless fsc.metrics.address gives them a listener of their own. On the
P2P side, the comm service talks to remote FSC nodes through the P2P host
(websocket, libp2p, or another), which the host providers of
HostProvidersGroup build for the type fsc.p2p.type
names.](../imgs/node-extension-points.svg)

**Restricting who calls which view.** Every command on the remote view API
passes the `viewservice.PolicyChecker` the view SDK provides: the built-in
signature and client check, then every checker in `viewsdk.PolicyCheckersGroup`.
Provide one from a module's `Install`; a refusal wraps `view.ErrDenied`. Details
and an ACL example:
[View Service](../platform/view/services/view-service.md#remote-view-api-access-control).

```go
c.Provide(func() viewsdk.PolicyCheckerEntry { return viewsdk.PolicyCheckerEntry{Checker: myACL} })
```

**Adding a P2P host.** The comm service talks to other nodes through the host
that `fsc.p2p.type` names, compared case-insensitively. The host providers are
`HostProviderEntry` values of the `fsc-host-providers` dig group
(`viewsdk.HostProvidersGroup`); the view module provides the `websocket` one.
A module adds a type by providing an entry in its `Install`; only the
constructor of the configured type runs. Install fails on an `fsc.p2p.type` no
entry has, and on two entries of one type. The constructor gets the node's
configuration, endpoint, metrics and tracing services in a `viewsdk.HostDeps`,
together with `IdentityKey`, the node identity's private key when the KMS driver
keeps it out of `fsc.identity.key.file` (such as in an HSM), and returns a
`driver.HostFactory` of `platform/view/services/comm/driver`,
whose `NewHost` builds the host. Before the constructor runs, the view module
adds the public key extractor of PEM-encoded x509 certificates to the endpoint
service, so a host for x509 identities sets only its public key ID synthesizer.
The kit `comm/commtest` checks a host
implementation (see [Testing](testing.md#shared-test-helpers)):

```go
func newNATSHost(deps viewsdk.HostDeps) (driver.HostFactory, error) {
	return nats.NewHostFactory(deps.Config, deps.Metrics)
}

c.Provide(func() viewsdk.HostProviderEntry {
	return viewsdk.HostProviderEntry{Provider: viewsdk.HostProvider{Type: "nats", New: newNATSHost}}
})
```

The libp2p host module adds the `libp2p` host this way, with the `Module` of
its `sdk` package (see
[Enabling the host](../platform/view/services/comm/libp2p.md#enabling-the-host)).

**Reporting application readiness.** `GET /readyz` answers 503 while a gate in
the `fsc-readiness-gates` dig group is not ready, with the gate's reason in the
body. The node's own gates, `draining`, `migrating` and `grpc server stopped`,
come first, and connection state comes after. A module provides a gate from
its `Install` for startup work of its own, such as loading parameters or
rebuilding a store. `NotReady` runs on every probe and must not block.
`/healthz` and the gRPC health service ignore these gates.

```go
c.Provide(func() viewsdk.ReadinessGateEntry { return viewsdk.ReadinessGateEntry{Gate: myGate} })
```

## Multi-network support

FSC can run against multiple Fabric networks simultaneously. Network names are
configured in `core.yaml`; access a specific network by name via
`FabricNetworkService(networkName)`. The Fabric module's `Init` builds and opens
every configured network under its context, and `AddNetwork` one added at
runtime under the context it is given. `FabricNetworkService` builds nothing: it
returns a network from then on, and an error naming the network before, so a
module looks networks up from its own `Init` on, not in `Install`.

## Fabric transaction patterns

Two patterns for assembling Fabric transactions:

- **Chaincode-mediated** — parties agree on input via views, one party invokes
  the chaincode, all wait for confirmation.
- **Approver-mediated** — parties assemble the RWSet directly, sign, and send to
  FSC-based approvers (who hold endorser keys) for submission to the ordering
  service.

Worked examples live in
[`docs/core-concepts.md`](../core-concepts.md#transaction-lifecycle-or-how-to-orchestrate-a-business-process).

## Where FSC sits in the ecosystem

- **[Panurus](https://github.com/LFDT-Panurus/panurus)** is a token layer built
  on top of FSC. It uses FSC's view/session model and FSC's `pkg/errors`.
- **[Chaguar Committer](https://github.com/Chaguar/committer)** is
  the validation/commit service the `chaguar` platform submits transactions to.
  It is a separate Go codebase with its own conventions; FSC shares its wire
  protocol, not its Go style.
