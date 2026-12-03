# Architecture: Agent Checklist

Read [Architecture and Dependency Injection](../dev/architecture.md) first. When
a change adds, wires or replaces a service:

- Register it in the platform's `sdk/dig/sdk.go`, and keep the call to the
  parent `p.SDK.Install()` in `Install()`.
- Treat a `digutils.Register` call in a platform SDK as API: views rely on it.
  After adding or removing one, run `go test ./internal/layout -update` and
  update the list in
  [The DI Install/Start pattern](../dev/architecture.md#the-di-installstart-pattern).
  In an application SDK, register only what one of its views looks up.
- Build a service whose constructor dials another system in `Start()` and
  register it before calling the parent `p.SDK.Start()`; never resolve it in
  `Install()`, where `digutils.Register` runs the constructor.
- In `Stop()`, stop the SDK's own components first, then call the wrapped SDK's
  `Stop()`. Never tear down in a goroutine waiting on `ctx.Done()`.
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
