# Architecture and dependency injection

## Platform layers

```text
platform/
├── view/      # Core: P2P comm, view execution, identity, storage, metrics/tracing
├── fabric/    # Fabric integration: chaincode, endorsement, vault, RWSet
└── fabricx/   # Chaguar integration (same structure as fabric/)
```

Each platform has an `sdk/dig/sdk.go` that wires services with
[uber/dig](https://github.com/uber-go/dig). SDKs compose hierarchically:

```text
BaseSDK → ViewSDK → FabricSDK → FabricXSDK → Application SDK
```

A platform depends on the platforms below it, never on those built on it: no
package under `platform/fabric/` imports `platform/fabricx/`. Where Fabric code
needs per-platform behavior, the platform built on it registers it. The
transaction formats are an example: `platform/fabric/protos` defines the
`TransactionEnvelope` and the Fabric format, and `platform/fabricx/protos`
registers the Chaguar format with `RegisterTransactionFormat` in an `init`
function.

## Module layout

The root module is split into layers, lowest first:

| Layer     | Directories                                    |
| --------- | ---------------------------------------------- |
| `pkg`     | `pkg/`, and `internal/` except the rows below  |
| `common`  | `platform/common/`, `internal/common/`         |
| `view`    | `platform/view/`, `internal/view/`             |
| `fabric`  | `platform/fabric/`, `internal/fabric/`         |
| `fabricx` | `platform/fabricx/`, `internal/fabricx/`       |
| `node`    | `node/`, `internal/node/`, `scripts/`          |

A package imports packages of its own layer and of the layers below it, never
of a layer above; test files count. A package under `internal/` takes the layer
of the path it mirrors, so `internal/fabric/core/x` is in the `fabric` layer.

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

## The DI Install/Start pattern

All services are registered and resolved through the DI container, the
`*dig.Container` that `Container()` returns; SDKs nested in each other share it.
`Install()` registers providers and **must call the parent SDK's `Install()`**;
`Start()` calls the parent SDK's `Start()`, before or after its own work (see
below), and resolves and starts services.

```go
func (p *SDK) Install() error {
    return errors.Join(
        p.Container().Provide(NewService),
        p.Container().Provide(NewDriver, dig.Group("drivers")),
        p.Container().Provide(NewProvider, dig.As(new(Interface))),
        p.SDK.Install(), // always call the parent
    )
}

func (p *SDK) Start(ctx context.Context) error {
    if err := p.SDK.Start(ctx); err != nil { // always call the parent
        return err
    }
    return p.Container().Invoke(func(svc *Service) error {
        return svc.Start(ctx)
    })
}
```

- Use `dig.In` structs to inject multiple dependencies; `dig.Group(...)` for
  collections (e.g. storage drivers register into the `db-drivers` group).
- Dependencies are resolved automatically via constructor injection.
- `Provide` only records a constructor. dig calls it the first time something
  resolves its type: an `Invoke`, the resolution of a constructor that
  depends on it, or `digutils.Register[T]`, which adds the service to the
  registry that views read with `GetService`.

**The services views can rely on.** Views get services from their context, which
looks them up in the registry. The platform SDKs register these, and a view may
rely on them on any node that runs the SDK:

- view SDK: `*comm.Service`, `*config.Provider`, `*endpoint.Service`,
  `*id.Provider`, `*kvs.KVS`, `*security.Rejections`, `*sig.Service`,
  `tracing.Provider`, `*view.Manager`, `*view.Registry`.
- Fabric SDK: `*fabric.NetworkServiceProvider`, `state.VaultService`.
- Chaguar SDK: `finality.ListenerManagerProvider`, `queryservice.Provider`,
  `*ledger.Provider`, `state.Certifier`.

The Fabric SDK wraps the view SDK and the Chaguar SDK wraps the Fabric SDK, so
each also registers the services listed before it. An application SDK
registers only the services its own views need. `TestRegisteredServices` in
`internal/layout` compares every `digutils.Register` call under `platform/`
with
[`internal/layout/testdata/registered-services.txt`](../../internal/layout/testdata/registered-services.txt),
so adding or dropping a registration shows in review. Regenerate the file with
`go test ./internal/layout -update`.

**A service that connects at start.** Some services can only be built by
talking to another system: they dial a node, read a remote configuration or
check a chain ID. Do not resolve such a service in `Install`, where
`digutils.Register` would run its constructor. Build it in `Start` and register
it before calling the `Start` of the SDK it wraps, the view SDK directly or
through the Fabric or Chaguar SDK:

```go
func (p *SDK) Start(ctx context.Context) error {
    var cfg Config
    if err := p.ConfigService().UnmarshalKey("mysvc", &cfg); err != nil {
        return err
    }
    svc, err := NewService(ctx, cfg) // dials the external system
    if err != nil {
        return err // the node does not start
    }
    if err := p.registry.RegisterService(svc); err != nil {
        return err
    }
    return p.SDK.Start(ctx)
}
```

The order matters because the view SDK's `Start` starts the comm layer and the
servers: a responder or a view-API call can run before the parent's `Start`
returns, and a service registered after that is missing for it. An SDK
installed next to the view SDK, instead of wrapping it, starts after the servers
are up and cannot close this window. The EVM IOU example
(`examples/evmiou/iou/sdk.go`) follows this pattern.

Work that needs the parent's services built, such as looking up a Fabric
network, goes after the parent's `Start`. Work that needs the networks running
goes in `PostStart`, after the parent's `PostStart`, because the Fabric SDK
starts delivery and the committer there. A view that runs before that work is
done must cope without it.

## Lifecycle and shutdown

`node.Node` runs `Install`, then `Start(ctx)`, then `PostStart(ctx)` on every
SDK, in install order. `Node.Stop` reverses that
([shutdown.md](../platform/view/services/shutdown.md)):

1. It calls `Drain(ctx)` on the `node.Drainer` in the node's registry, bounded
   by `fsc.shutdown.drainTimeout`. The view SDK registers the view manager,
   which refuses new work and waits for running views.
2. It cancels the `ctx` passed to `Start`.
3. It calls `Stop()` on every SDK in reverse install order, bounded by
   `fsc.shutdown.teardownTimeout`.

So an SDK that wraps another stops its own components in `Stop()` and then calls
the wrapped SDK's `Stop()`: what it uses (the KVS, comm, the servers of the view
SDK) is still running while it stops. Do not tear down in a `ctx.Done()`
goroutine: nothing orders it against the other SDKs. The drain needs nothing
from an SDK; `Drain` is not part of `commondig.SDK`, so wrappers need not pass
it through.

## Listeners and view transports

The view SDK (`platform/view/sdk/dig`) owns the `fsc.grpc.enabled`,
`fsc.web.enabled` and `fsc.view.remote.enabled` flags: a disabled listener's
constructor is never called, whatever implementation is installed, and with the
remote view API disabled no backend is mounted.

**Replacing a listener.** The `fsc.grpc` and `fsc.web` listeners are the
`GRPCServer` and `WebServer` interfaces, built by a `GRPCServerConstructor` and
a `WebServerConstructor`. Decorate the constructor in a child SDK's `Install`,
after calling the parent. The decorator returns a constructor, not a server, so
the built-in listener is never built and never binds a port, and the SDK still
calls the replacement only when the listener is enabled:

```go
p.Container().Decorate(func(viewsdk.GRPCServerConstructor) viewsdk.GRPCServerConstructor {
    return mygrpc.New // func(driver.ConfigService) (viewsdk.GRPCServer, error)
})
```

A replacement must expose the connection's TLS state to handlers as the built-in
listeners do (the view service binds commands to a verified client certificate),
and `Stop` must wait for in-flight handlers. `SDK.Start` calls a `WebServer`'s
`Start` inline, so it must return once the listener serves, or with the error
that prevents it; a `GRPCServer`'s `Start` serves until `Stop`, in a goroutine
of its own.

**Adding a view transport.** The remote view API is mounted by `Backend`s,
collected from the `view-remote-backends` dig group. `SDK.Start` mounts the ones
`fsc.view.remote.backends` lists, in list order, and fails on a listed name no
backend has. Provide one and list its name:

```go
p.Container().Provide(newNATSBackend, dig.Group(viewsdk.BackendsGroup))
```

```yaml
fsc:
  view:
    remote:
      enabled: true
      backends: [grpc, nats]
```

The SDK constructs every backend in the group to read its name, so a backend's
constructor must be free of side effects; `Mount` acquires what the transport
needs and returns an error if a prerequisite, such as its listener, is missing.

**Restricting who calls which view.** Every command on the remote view API
passes the `server.PolicyChecker` the view SDK provides: the built-in signature
and client check, then every checker in the `fsc-view-policy-checkers` dig
group. Provide one from a child SDK's `Install`; a refusal wraps
`view.ErrDenied`. Details and an ACL example:
[View Service](../platform/view/services/view-service.md#remote-view-api-access-control).

```go
p.Container().Provide(func() viewsdk.PolicyCheckerEntry { return viewsdk.PolicyCheckerEntry{Checker: myACL} })
```

**Reporting application readiness.** `GET /readyz` answers 503 while a gate in
the `fsc-readiness-gates` dig group is not ready, with the gate's reason in the
body. The node's own gates, `draining`, `migrating` and `grpc server stopped`,
come first, and connection state comes after. A child SDK provides a gate from
its `Install` for startup work of its own, such as loading parameters or
rebuilding a store. `NotReady` runs on every probe and must not block.
`/healthz` and the gRPC health service ignore these gates.

```go
p.Container().Provide(func() viewsdk.ReadinessGateEntry { return viewsdk.ReadinessGateEntry{Gate: myGate} })
```

## Multi-network support

FSC can run against multiple Fabric networks simultaneously. Network names are
configured in `core.yaml`; access a specific network by name via
`FabricNetworkService(networkName)`.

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
  on top of FSC. It uses FSC's view/session model and FSC's `pkg/utils/errors`.
- **[Chaguar Committer](https://github.com/Chaguar/committer)** is
  the validation/commit service the `fabricx` platform submits transactions to.
  It is a separate Go codebase with its own conventions; FSC shares its wire
  protocol, not its Go style.
