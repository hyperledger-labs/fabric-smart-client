# Architecture: Agent Checklist

Read [Architecture and Dependency Injection](../dev/architecture.md) first. When
a change adds, wires or replaces a service:

- Wire it in the platform module's `sdk/dig/sdk.go`: provide and decorate in
  `Install`, which never invokes; invoke and register in `Init`.
- Treat a `digutils.Register` call in a platform SDK as API: views rely on it.
  After adding or removing one, run `go test ./internal/layout -update` and
  update the list in
  [Modules and the SDK](../dev/architecture.md#modules-and-the-sdk).
  In an application SDK, register only what one of its views looks up.
- Build a service whose constructor dials another system in the module's
  `Start` and register it there; never resolve it in `Install` or `Init`.
- In `Stop`, stop only the module's own components; `sdk.Wrap` stops the
  modules below afterwards. Never tear down in a goroutine waiting on
  `ctx.Done()`.
- Replace a listener by decorating its constructor, never the built server, so a
  disabled listener is never built.
- Keep backend constructors free of side effects: the SDK constructs every
  backend in the group just to read its name.
- Never add a field with security meaning to an existing view-API message; add a
  new command type ([Conventions → Security](../dev/conventions.md#security)).
- Align with the Chaguar committer only on the wire protocol, not on its Go
  style.
- Put a new package under `internal/` unless applications are meant to import
  it, and run `go test ./internal/layout -update` after adding, moving or
  removing a package
  ([Module layout](../dev/architecture.md#module-layout)).
- Never add a line to `internal/layout/testdata/layering-exceptions.txt` for
  an import you introduce: fix the import instead. Add one by hand only for a
  violation that is already on `main`, when rebasing onto it.
- When `TestPublicAPIExposesNoInternalType` fails, move the type the public
  symbol names into a public API package (as `ChaincodeEvent` went to
  `platform/fabric/driver`) or stop the symbol from naming it; do not move the
  whole internal package back. The libp2p host and the chaincode query module
  import no root `internal/` package.
