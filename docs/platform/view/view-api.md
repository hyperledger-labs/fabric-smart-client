# View API

The View API is the public programming surface of the Fabric Smart Client (FSC)
View platform. It is the set of contracts application code implements and
consumes when defining protocols, opening sessions, composing nested views, and
interacting with node services.

The public contracts are defined in the `platform/view` package. The registry of
view factories and responders, the view manager interface and `WrapContext` are
in `platform/view/services/viewservice`; the view manager and its contexts are
internal (`internal/view/viewservice`).

This document focuses on the public API and its runtime semantics. For the
internal orchestration model, see the [View service](services/view-service.md).
For the platform-level architecture, see the
[View SDK architecture](view-sdk.md).

## Overview

At the API level, a view-based FSC application is built from four concepts:
view, context, session and identity.
[Core concepts](../../core-concepts.md#design-key-ingredients) defines views,
sessions and identities, and the
[Programming model guide](programming-model.md#core-concepts) shows how an
application uses them. This page specifies their contracts.

The typical lifecycle is:

1. A caller resolves or constructs a view instance.
2. The runtime creates a `view.Context`.
3. The view executes through `Call(context)`.
4. The view uses the context to retrieve services, open sessions, invoke nested
   views, and manage cleanup.
5. In the standard `InitiateView` and responder execution paths, the runtime
   disposes the context when the protocol branch completes.

## Packages

Two packages are relevant when writing and exposing views:

- `platform/view`: Public contracts for view code.
- `platform/view/services/viewservice`: The registry of factories and
  responders, the view manager interface, and running views.

The first package is the programming API. The second package registers the
factories and responders and gives access to the internal view manager that
instantiates and dispatches those contracts.

## View

The core abstraction is `view.View`:

```go
type View interface {
    Call(context Context) (any, error)
}
```

A view is a unit of distributed application logic. A view may:

- start a protocol with one or more remote parties;
- respond to an incoming protocol step;
- invoke other views as sub-steps of a larger protocol;
- access node services through the supplied context.

The return value is application-defined. The runtime passes it back to the
caller: local execution, and `CallView` through the view service, over gRPC and
HTTP alike.

The view client sends `CallView` and `StreamCallView` once and never retries
them, because views are not idempotent and a retry could run the same business
process twice. Both take a context first, which bounds the call, or the whole
stream. If the client cannot connect to the node, the call fails before the
request is sent and the view does not run. If the call fails after the request
is sent, for example with `codes.Unavailable` or `codes.DeadlineExceeded`, or
because its context ended, the outcome is unknown: the view may have run fully
or partially. The caller decides whether running it again is safe.

## Context

`view.Context` is the execution environment for a running view:

```go
type Context interface {
    GetService(v any) (any, error)
    ID() string
    RunView(view View, opts ...RunViewOption) (any, error)
    Me() Identity
    IsMe(id Identity) bool
    Initiator() View
    GetSession(caller View, party Identity, boundToViews ...View) (Session, error)
    Session() Session
    Context() context.Context
    OnError(callback func())
}
```

### Service access

`GetService(v)` retrieves a service by type from the runtime.

The runtime first checks services registered in the current view context and
then falls back to the node-level service provider.

This is the standard mechanism for accessing installed node services from a
view, such as identity providers, stream services, Fabric services, persistence
helpers, and application-specific services.

### Execution identity

`Me()` returns the local identity bound to the current view context.

`IsMe(id)` checks whether the node has a signer for a given identity. That
covers every identity of the node, not only `Me()`. A protocol uses it when it
accepts several identities for the same node and needs to decide which branch
to execute locally.

### Initiator and execution role

`Initiator()` returns the initiator view associated with the current execution
branch.

For an initiator context, this is typically the outermost initiating view. For
responder contexts, it is usually unset unless a nested execution explicitly
switches into initiator mode through `RunView` options.

This matters because outbound sessions are scoped by the calling view
identifier. In practice, an initiator typically opens sessions with:

```go
session, err := viewCtx.GetSession(viewCtx.Initiator(), party)
```

### Context identifier

`ID()` returns the FSC context identifier for the current protocol branch.

This identifier is used internally by FSC to correlate protocol execution,
responder reuse, and session metadata. It is not the same as the Go
`context.Context`.

### Nested view execution

`RunView(view, opts...)` executes another view from within the current view.

This is the main composition mechanism for larger protocols. Depending on the
supplied options, the runtime may:

- reuse the same FSC context;
- create a child context;
- override the default responder session;
- override the initiator associated with the nested execution.

Nested execution does not bypass the runtime. The same lifecycle rules, tracing,
error cleanup, and session semantics still apply.

### Running a view under another Go context

In the normal case a view runs the next one with `viewCtx.RunView(v)`. The
nested view runs in a child context with the same Go context as the caller, so
the request's deadline, cancellation and trace apply to it as well. No context
is passed: the view context is the request, and `viewCtx.Context()` already
returns its context.

Sometimes a nested view needs a context of its own:

- a deadline for one step rather than for the whole request, such as one
  ping/pong round, or one attempt of an endorser that the caller replaces with
  the next one when it does not answer in time;
- a cancel of its own, such as a chaincode event listener that the caller stops
  before the request ends;
- work that must outlive the request, which runs on
  `context.WithoutCancel(viewCtx.Context())` and keeps the trace.

For these, wrap the view context with `WrapContext` from
`platform/view/services/viewservice` and run the view on the wrapper:

```go
ctx, cancel := context.WithTimeout(viewCtx.Context(), roundTimeout)
defer cancel()

res, err := viewservice.WrapContext(ctx, viewCtx).RunView(v)
```

The wrapper is the same view context with `ctx` as its Go context. `RunView`
on it runs `v` in a child context, as on `viewCtx`, so `AsResponder`,
`AsInitiator` and `WithSameContext` keep their meaning, and `v` sees `ctx` in
`viewCtx.Context()`. Derive `ctx` from `viewCtx.Context()` unless the work is
detached on purpose; a context from `context.Background()` loses the trace and
outlives the request. `WrapContext` panics if the view context is not one the
view manager created or derived.

The [pingpong sample](../../../integration/fsc/pingpong/README.md) runs each
round this way, in `runRound`.

### Session access

`GetSession(caller, party, boundToViews...)` returns a session to a remote party
for the given caller view.

The runtime caches sessions by the caller view's type and the remote identity.
If an open session already exists, it is reused. If not, the runtime resolves
the target identity to an endpoint and opens a new session.

The `caller` argument is part of the session scope. If a new session must be
created and `caller` is `nil`, the runtime returns an error.

When `GetSession` opens a new session, it also registers it under the type of
each view passed in `boundToViews`, so later protocol steps that ask for one of
those views share the same session. A session it reuses is not bound to them.

`Session()` returns the default responder session. This is only meaningful for
responder-style execution. For an initiator context, it usually returns `nil`.

### Go context and tracing

`Context()` returns the underlying Go `context.Context` associated with the
current execution.

Use this when calling services that require a standard Go context for
cancellation, deadlines, or trace propagation.

The Go context carries the running view's span:
`trace.SpanFromContext(ctx.Context())` returns it, and a span started from
`ctx.Context()` is its child. A view that needs a span of its own, for example
around a receive loop, takes a tracer from the node's tracer provider:

```go
tracerProvider, err := tracing.GetProvider(ctx)
if err != nil {
    return nil, err
}
spanCtx, span := tracerProvider.Tracer("my_view").Start(ctx.Context(), "receive")
defer span.End()
```

`tracing` is `platform/view/services/tracing`.

### Error cleanup

`OnError(callback)` registers a cleanup callback for the current execution
branch.

This is an error-path cleanup mechanism. The runtime invokes these callbacks
when the execution returns an error or panics, and never when it succeeds, so
they are no substitute for a finalizer.

Use `OnError` for releasing temporary resources, rolling back in-memory state,
or closing application-owned resources that should only be cleaned up on
failure.

### Running views concurrently

A view may call `RunView` on its context from several goroutines at once, for
example to send a message to several parties in parallel. Each call runs its
view in a child context of its own, with its own error callbacks: a view that
fails runs only the callbacks it registered. `WithSameContext()` runs the view
in the parent context instead, where a failing view also runs the callbacks of
the views next to it, so concurrent views should not use it.

The views share everything else in the context. Every party they talk to sees
the context's identifier, and a party that knows it can open sessions that join
this context with responders of its own. Views that should not share a context
with their parties start with the manager's `InitiateView`, which gives each
one a context of its own.

The views also share the session cache. `GetSession` caches a session by the
type of the caller view and by the node the party resolves to, so views with
the same caller view type that talk to the same node get the same session. If
they ask at the same time, each may open a session, and the context keeps and
closes only the last one. Each concurrent view therefore needs a caller view
type or a remote node of its own.

The Go context is shared too, so cancelling it stops all the views, and so are
the services of the context, including one that a view registers while running
(see [Mutable context](#mutable-context)). Each view starts its own span under
the span of the parent.

A fan-out runs one view per party and waits for all of them:

```go
errs := make([]error, len(parties))
var wg sync.WaitGroup
for i, party := range parties {
    wg.Go(func() {
        _, errs[i] = viewCtx.RunView(&Push{To: party, Msg: msg})
    })
}
wg.Wait()
```

This is how the server of the [chat example](../../../examples/chat/README.md)
pushes every post to the members of a channel, in `post` in
[`examples/chat/views/server.go`](../../../examples/chat/views/server.go).
`Push` opens its session with `session.NewJSON(ctx, p, p.To)`, which calls
`GetSession(p, p.To)`, and every member runs on a node of its own, so each view
has a session of its own.

## Mutable context

The view manager's contexts also implement `view.MutableContext`:

```go
type MutableContext interface {
    ResetSessions() error
    PutService(v any) error
}
```

This holds for the context the view manager creates and for every context that
`RunView` derives from it, with or without `WithSameContext`. Both methods act
on that root context, so whatever a view changes is visible to every view of
the same context:

- `PutService` registers a service that `GetService` returns before the
  services of the node. The runtime uses it to inject the stream object of a
  gRPC or web streaming call.
- `ResetSessions` closes and forgets every session opened or registered in the
  context, including those another view of the context is still using. The
  default session of a responder stays open, and `Session` still returns it.

`view.Context` itself does not include these methods, so a context built
elsewhere, such as a test fake, may not implement `MutableContext`. Check the
type assertion.

## RunView options

`RunViewOption` customizes nested execution:

```go
type RunViewOption func(*RunViewOptions) error
```

The public helpers are:

- `AsResponder(session)`: Runs the nested view with the given session as the
  default responder session.
- `AsInitiator()`: Marks the nested execution as an initiator branch.
- `WithViewCall(f)`: Executes an inline function instead of the `Call` method of
  the supplied view.
- `WithSameContext()`: Reuses the current FSC context instead of creating a
  child context.

No option replaces the Go context; see
[Running a view under another Go context](#running-a-view-under-another-go-context).

Important semantics:

- Options are applied in order.
- If `WithViewCall(f)` is supplied, the runtime executes `f` instead of
  `view.Call(...)`.
- `AsInitiator()` is only meaningful when the nested execution should behave as
  a new initiator branch, for example when a responder temporarily starts an
  outbound protocol.
- In the standard child-context path, `AsInitiator()` rebinds the current
  default responder session under the nested initiator view. If the current
  context has no default responder session, the conversion fails.

## Session model

The View API models node-to-node communication through `view.Session`:

```go
type Session interface {
    Info() SessionInfo
    Send(ctx context.Context, payload []byte) error
    SendError(ctx context.Context, payload []byte) error
    Receive() <-chan *Message
    Close()
}
```

### Send and receive

`Send` transmits an application payload to the remote party using the provided
context.

`SendError` transmits an error response using the provided context. This method
sets the message status to `view.ERROR`, allowing the recipient to distinguish
protocol failures from normal payloads.

The payload passed to `SendError` is transmitted as-is. When a responder view
returns an error from `Call`, the P2P runtime forwards `err.Error()` verbatim to
the remote caller via `SendError` — it does not inspect, wrap, or redact it. The
runtime's job is only to decide _that_ an error gets returned; deciding _what_
information that error is allowed to contain is the application's
responsibility. Since the remote party may be untrusted, responder views should
return business-logic errors verbatim (callers legitimately need that detail to
react, and tests rely on it), but should wrap or replace errors that could carry
internal detail (stack-adjacent context, file paths, credentials) with a
sanitized message before returning them.

`Receive()` returns a channel of incoming `Message` values. Views typically
consume it with a `select` and an explicit timeout rather than waiting
indefinitely.

`Close()` releases resources associated with the logical session.

### Message

Incoming messages are represented as:

[`view.Message`](../../../platform/view/session.go) carries the payload in
`Payload`, the outcome in `Status`, and the metadata listed below.

The `Status` field uses the constants:

- `view.OK` with value `200`
- `view.ERROR` with value `500`

The metadata are part of the API contract:

- `SessionID`: Logical session identifier used by the comm layer.
- `ContextID`: FSC context identifier associated with the sender.
- `Caller`: String identifier of the calling view on the remote side.
- `FromEndpoint`: Remote endpoint identifier.
- `FromPKID`: Public key identifier verified by the transport.
- `Ctx`: Go context propagated with the message, used for tracing and
  cancellation-aware receive handling.
- `Protocol`: Stable protocol name `<component>/<name>` that the session's
  initiator states; empty if its view declares none or the message comes from a
  responder.
- `Versions`: Encoded version of each component's formats that the session's
  initiator chose, stated on every message the initiator sends; `nil` on a
  responder's messages.

`Message.Caller` is the remote view identifier. It is not the same as the remote
node identity.

### SessionInfo

`Info()` returns:

```go
type SessionInfo struct {
    ID             string
    Caller         Identity
    CallerViewID   string
    RemoteEndpoint string
    RemotePKID     []byte
    LocalPKID      []byte
    Closed         bool
}
```

This metadata serves a different purpose than `Message`:

- `Caller`: Authenticated identity of the remote peer, on a session the remote
  peer opened. It is empty on a session this node opened and on a session
  between views in one process.
- `CallerViewID`: Identifier of a view at one end of the session, for logging.
- `RemoteEndpoint` and `RemotePKID`: Transport-level routing and verification
  data for the remote peer.
- `LocalPKID`: The public key identifier of the local node — the local-side
  counterpart of `RemotePKID`. It is the identifier of the key-pair that
  instantiated the local communication stack. Views can use it to resolve the
  local identity (for example to retrieve a signer) without additional lookups,
  symmetrically to how `RemotePKID` identifies the remote peer.
- `Closed`: Cached session state as reported by the runtime.

The distinction between `Message.Caller` and `SessionInfo.Caller` is important:

- `Message.Caller` identifies the remote view type.
- `SessionInfo.Caller` identifies the remote node, on a session the remote node
  opened.

## Identity

`view.Identity` is the identity type used by the View API:

```go
type Identity []byte
```

It wraps the byte representation of a lower-level identity. Views
should treat it as an opaque identity value. The runtime, endpoint service, and
communication layer are responsible for resolving it, comparing aliases, and
binding it to authenticated peers.

## Factories and registration

The public `platform/view` package defines the contracts a view implements.
Exposing those views through a node uses
`platform/view/services/viewservice`.

The factory contract, `view.Factory` in `platform/view`, is:

```go
type Factory interface {
    NewView(in []byte) (View, error)
}
```

Factories are used to construct view instances from external calls such as:

- local CLI invocations;
- gRPC view calls;
- web view calls.

The registration methods of `viewservice.Registry` include:

- `RegisterFactory(id, factory)`: Associates an external view identifier such as
  `create` or `query` with a factory.
- `RegisterResponder(responder, initiatedBy)`: Associates a responder view with
  an initiator view.
- `RegisterResponderWithIdentity(responder, id, initiatedBy)`: Registers the
  same mapping with an explicit responder identity.
- `RegisterResponderWithOptions(responder, initiatedBy, opts...)`: Registers the
  mapping with options: `WithIdentity(id)`; `WithAuthorizer(a)`, which decides
  which remote nodes may start the responder (see
  [Authorizing responders](programming-model.md#authorizing-responders)); and
  `WithProtocol(component, name)`, which also registers the responder under a
  stable protocol name (see
  [Protocol names](programming-model.md#protocol-names)).

Two identifier systems are involved:

- **Factory IDs** are external names used by callers to instantiate views.
- **View identifiers** are internal type-derived identifiers used by the runtime
  to scope sessions and responder mappings.

This distinction is important when reading logs and runtime documentation. A
factory ID such as `create` is not the same thing as the internal identifier of
the resulting view type.

## Execution roles

At the API level, a view usually executes in one of two roles.

### Initiator

An initiator view starts a protocol branch and opens sessions to other parties.

Typical characteristics:

- `Initiator()` returns the initiating view.
- `Session()` is usually `nil`.
- outbound sessions are opened with `GetSession(...)`.

### Responder

A responder view is usually executed because an incoming protocol step arrived
from another FSC node. The same responder-style semantics can also be introduced
locally through nested execution options such as `AsResponder(session)`.

Typical characteristics:

- `Session()` returns the default responder session.
- the view usually begins by receiving or decoding input from that session;
- the runtime determines the responder through the registration map.

Views can temporarily switch role through nested execution options such as
`AsResponder(session)` and `AsInitiator()`.

## Example

The
[Programming model guide](programming-model.md#initiator-and-responder-pattern)
has a complete ping/pong initiator and responder that use this API. An initiator
resolves an identity, opens a session with
`GetSession(viewCtx.Initiator(), party)`, sends with `Send`, and reads the reply
from `Receive()`, checking `Message.Status` for `view.ERROR`. A responder reads
from `Session()` and replies on the same session with `Send` or `SendError`.

[`examples/signedpingpong`](../../../examples/signedpingpong/README.md)
extends the pattern with message signing based on `SessionInfo.LocalPKID` and
`SessionInfo.RemotePKID` (see
[Symmetric signing with session identity](programming-model.md#symmetric-signing-with-session-identity)).

For a walkthrough of how initiators, responders, contexts and the registry
interact at runtime, see the [View service](services/view-service.md).
