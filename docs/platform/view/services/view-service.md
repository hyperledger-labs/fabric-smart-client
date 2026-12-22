# View service

The view service is the core orchestration layer of the Fabric Smart Client
(FSC) that manages the lifecycle of views, contexts, and inter-node
communication protocols. It provides a high-level abstraction for executing
business logic through views while handling session management, identity
resolution, and distributed protocol coordination.

## Overview

The view service enables developers to write business logic as "views" -
self-contained units of work that can initiate protocols, respond to requests,
and communicate with other FSC nodes. The service manages:

- **View Lifecycle**: Creation, execution, and cleanup of view instances
- **Context Management**: Isolated execution environments for views with session
  and identity management
- **Protocol Coordination**: Initiator/responder patterns for distributed
  protocols
- **Session Management**: Multiplexed communication channels between nodes
- **Registry**: Factory pattern for view instantiation and responder
  registration

## Architecture

### Core components

```mermaid
graph TB
    accTitle: View service components
    accDescr: The view manager uses the view registry and the context factory and holds the view contexts; a context uses the session manager and the P2P service. The manager also runs view instances, which run through RunViewNow.
    Manager[View Manager]
    Registry[View Registry]
    ContextFactory[Context Factory]
    Context[View Context]
    Sessions[Session Manager]
    P2P[P2P Service]

    Manager --> Registry
    Manager --> ContextFactory
    Manager --> Context
    Context --> Sessions
    Context --> P2P

    subgraph "View Execution"
        View[View Instance]
        RunView[RunViewNow]
        View --> RunView
    end

    Manager --> View
```

#### View manager

The `Manager` is the central orchestrator responsible for:

- **Context Lifecycle**: Creating, tracking, and disposing view contexts
- **View Instantiation**: Delegating to the registry to create view instances
- **Protocol Initiation**: Starting new protocols as an initiator
- **Responder Coordination**: Creating contexts for incoming protocol requests
- **Metrics**: Tracking active contexts and view executions

**Key Methods:**

- `InitiateView(ctx, view)`: Starts a new protocol with the given view as
  initiator
- `InitiateContext(ctx, view)`: Creates a context for a view without executing
  it
- `NewResponderContext(ctx, contextID, session, me, remote)`: Creates or joins a
  context for responding to a remote request, and returns the func that releases
  it

#### View context

The `Context` provides the execution environment for views, implementing the
`view.Context` interface:

**Identity & Session Management:**

- `Me()`: Returns the local identity bound to this context
- `IsMe(id)`: Checks whether the node has a signer for an identity
- `Session()`: Returns the default session (for responders)
- `GetSession(caller, party)`: Gets or creates a session to a remote party

**Service Access:**

- `GetService(type)`: Retrieves services (local context-scoped or global)
- `PutService(service)`: Registers a service in the local context scope

**View Execution:**

- `RunView(view, opts...)`: Executes a view within this context
- `Initiator()`: Returns the initiator view (if this is an initiator context)

**Lifecycle:**

- `OnError(callback)`: Registers cleanup callbacks for error handling
- `Dispose()`: Releases all resources (sessions, callbacks)

#### Context factory

The `ContextFactory` creates view contexts with proper initialization:

- `NewForInitiator(ctx, contextID, id, view)`: Creates a context for an
  initiator view
- `NewForResponder(ctx, contextID, me, session, remote)`: Creates a context for
  a responder view

The factory wires together:

- Service provider (global services)
- Session factory (for creating communication sessions)
- Endpoint service (for identity resolution)
- Identity provider (for local identities)
- Tracer (for observability)

#### View registry

The `Registry` manages view factories and responder mappings:

**Factory Registration:**

- `RegisterFactory(id, factory)`: Maps a view ID to a factory
- `NewView(id, input)`: Creates a view instance using the registered factory

**Responder Registration:**

- `RegisterResponder(responder, initiatedBy)`: Maps an initiator to a responder
  view
- `RegisterResponderWithIdentity(responder, id, initiatedBy)`: Maps with a
  specific identity
- `RegisterResponderWithOptions(responder, initiatedBy, opts...)`: Maps with
  `WithIdentity`, `WithAuthorizer` (see
  [Authorizing responders](../programming-model.md#authorizing-responders)) and
  `WithProtocol` (see [Protocol names](../programming-model.md#protocol-names))
- `GetResponder(initiatedBy)`: Retrieves the responder for an initiator
- `ResponderForCaller(protocol, caller)`: Returns the responder, identity and
  authorizer for a protocol name or, if none is registered under it, for a
  caller ID
- `ExistResponderForCaller(caller)`: `ResponderForCaller` without the authorizer

The identity and authorizer are kept per initiator, so one responder can answer
several initiators with a different identity and authorizer for each.
Registering again for an initiator replaces its responder and identity, and its
authorizer and protocol name only if the new registration sets them.

**View Identification:**

- Uses reflection to generate unique identifiers: `<package>/<type>`
- Caches identifiers for performance

#### Session manager

The `Sessions` component manages communication sessions within a context:

- **Session Caching**: Sessions are cached by `(viewID, partyID)` tuple
- **Session Reuse**: Existing open sessions are reused when possible
- **Session Lifecycle**: Tracks session state (open/closed)
- **Default Session**: Responder contexts have a default session from the
  initiator

**Key Operations:**

- `Put(viewID, party, session)`: Caches a session
- `Get(viewID, party)`: Retrieves a cached session
- `GetFirstOpen(viewID, parties...)`: Finds the first session from a list of
  party resolvers, calling each only if the earlier parties had none; a closed
  session is removed and reported as missing
- `Reset()`: Clears all sessions

## View lifecycle

### Initiator flow

```mermaid
sequenceDiagram
    accTitle: Initiator flow
    accDescr: InitiateView makes the manager create a context through the context factory and run the view in it. The view gets a session for a party, sends a message to the remote node and receives the response. The result goes back through the context to the manager, which disposes of the context and returns the result.
    participant User
    participant Manager
    participant ContextFactory
    participant Context
    participant View
    participant Session
    participant Remote

    User->>Manager: InitiateView(ctx, view)
    Manager->>ContextFactory: NewForInitiator(ctx, contextID, id, view)
    ContextFactory->>Context: Create Context
    Context-->>Manager: Context
    Manager->>Context: RunView(view)
    Context->>View: Call(context)

    View->>Context: GetSession(caller, party)
    Context->>Session: NewSession(...)
    Session-->>Context: Session

    View->>Session: Send(message)
    Session->>Remote: Network Message

    Remote-->>Session: Response
    Session-->>View: Receive()

    View-->>Context: Result
    Context-->>Manager: Result
    Manager->>Context: Dispose()
    Manager-->>User: Result
```

**Steps:**

1. **Initiation**: User calls `Manager.InitiateView(ctx, view)`
2. **Context Creation**: Manager creates a new context via
   `ContextFactory.NewForInitiator`
3. **Context Registration**: Manager registers the context in its internal map
4. **View Execution**: Manager calls `Context.RunView(view)` which invokes
   `view.Call(context)`
5. **Session Creation**: View requests sessions via
   `context.GetSession(caller, party)`
6. **Communication**: View sends/receives messages through sessions
7. **Completion**: View returns result
8. **Cleanup**: Manager calls `context.Dispose()` and removes context from map

### Responder flow

```mermaid
sequenceDiagram
    accTitle: Responder flow
    accDescr: For an incoming message the P2P service looks up the responder, its identity and authorizer in the registry and, if an authorizer is set, authorizes the sender. The manager joins the existing context or creates and registers a new one. The responder runs in the context, uses its default session to send and receive, and returns. The P2P service releases the context, which the manager disposes of after the last responder.
    participant Remote
    participant P2P
    participant Manager
    participant Registry
    participant ContextFactory
    participant Context
    participant Responder

    Remote->>P2P: Incoming Message
    P2P->>Registry: ResponderForCaller(protocol, caller)
    Registry-->>P2P: Responder View, identity, authorizer
    opt Authorizer set
        P2P->>P2P: authorize sender
    end

    P2P->>Manager: NewResponderContext(ctx, contextID, session, me, remote)

    alt Context Exists
        Manager->>Context: Join (attach session if new)
    else New Context
        Manager->>ContextFactory: NewForResponder(...)
        ContextFactory->>Context: Create Context
        Manager->>Context: Register
    end

    P2P->>Context: RunView(responder)
    Context->>Responder: Call(context)

    Responder->>Context: Session()
    Context-->>Responder: Default Session

    Responder->>Context: Send/Receive

    Responder-->>Context: Result
    Context-->>P2P: Complete

    P2P->>Manager: release()
    alt Last Responder
        Manager->>Context: Dispose()
    end
```

**Steps:**

1. **Message Arrival**: P2P service receives an incoming message
2. **Responder Lookup**: P2P queries `Registry.ResponderForCaller` to find the
   responder view; if it has an authorizer, the authorizer must accept the
   sender before a context or session is created
3. **Context Resolution**: P2P calls `Manager.NewResponderContext` to create a
   context, or to join the context with that ID if one exists
4. **View Execution**: P2P runs the responder view in the context
5. **Session Access**: Responder accesses the default session via
   `context.Session()`
6. **Communication**: Responder sends/receives messages through the session
7. **Completion**: Responder returns result
8. **Cleanup**: P2P calls the release func; the context is disposed when its
   last responder releases it

Several responders can run in one context, for example when a node receives two
sessions of the same protocol. Each responder runs on its own go context, so
that one responder returning does not cancel another. The shared context, and
every session registered in it, lives until the last responder releases it,
either by returning or because its go context is done.

A message from a remote node reaches the P2P service through the comm service
and runs a responder as in the chart above. The admission checks before it, and
the error reply each one sends, are in
[Error replies a node sends unasked](comm/readme.md#error-replies-a-node-sends-unasked).

## Context types

### Parent context

The `Context` struct is the main implementation of `view.Context` and
`ParentContext`. It provides:

- Full context functionality
- Session management
- Service provider integration
- Error callback registration
- Cleanup and disposal

### Child context

The `ChildContext` wraps a parent context to provide:

- **Session Override**: Can override the default session
- **Initiator Override**: Can override the initiator view
- **Error Callbacks**: Maintains its own list of error callbacks
- **Delegation**: Delegates most operations to the parent

**Use Cases:**

- Running a view with a different session
- Temporarily acting as an initiator from a responder context
- Isolating error handling for nested view executions

### Wrapped context

The `WrappedContext` wraps a parent context to provide a different
`context.Context`:

- Overrides the Go context while delegating all other operations
- Used for propagating cancellation, deadlines, and trace spans
- Maintains the same view context semantics

## Session management

### Session lifecycle

1. **Creation**: Sessions are created via `SessionFactory.NewSession`
2. **Caching**: Sessions are cached in the context's `Sessions` manager
3. **Reuse**: Existing open sessions are reused when `GetSession` is called
4. **Closure**: Sessions are closed when the context is disposed
5. **Cleanup**: Session factory deletes each session by its ID and remote PKID

### Session scoping

Sessions are scoped by:

- **View ID**: The identifier of the calling view's Go type, so two values of
  one type share a session
- **Party ID**: The identity of the remote party

This allows different views to have independent sessions to the same party.
Child views run in their parent's context, so a child view that passes
`Initiator()` as caller gets the session its initiator opened. A child view
that a responder runs with `AsInitiator()` is its own initiator, and the
received session is registered under it for the caller.

### Session resolution

When `GetSession(caller, party)` is called:

1. Check for cached session by `(viewID, party)`
2. If found and open, return it
3. If not found, resolve the party identity:
   - Try the party identity as-is
   - Try resolving via endpoint service
   - Try resolving as a label via the identity service
4. Create a new session to the resolved identity
5. Cache and return the session

## View execution

### RunViewNow

The `RunViewNow` function is the core view execution engine:

```go
func RunViewNow(parent ParentContext, v view.View, opts ...view.RunViewOption) (any, error)
```

**Execution Flow:**

1. **Option Compilation**: Parse run options (AsInitiator, AsResponder,
   SameContext, etc.)
2. **Context Selection**: Use parent context or create a child context based on
   options
3. **Tracing**: Start a new trace span for the view execution
4. **Context Creation**:
   - If `SameContext`: Wrap parent with new Go context
   - If `AsInitiator`: Create child context with initiator set
   - Otherwise: Create child context with optional session override
5. **Panic Recovery**: Wrap execution in defer/recover to handle panics
6. **View Invocation**: Call `view.Call(context)` or execute the provided call
   function
7. **Error Handling**: On error, call `context.Cleanup()` to invoke error
   callbacks
8. **Result Return**: Return the view's result

### Run options

- `AsInitiator()`: Run as an initiator (sets `context.Initiator()`)
- `AsResponder(session)`: Run as a responder with a specific session
- `WithViewCall(func)`: Execute a function instead of `view.Call`
- `WithSameContext()`: Run in the parent view context instead of creating a
  child view context

The view runs under the Go context of the view context it is run on. To run it
under another one, such as a deadline for one step, run it on
`WrapContext(ctx, viewCtx)` (see below).

### Helper functions

`AsResponderCall`, `AsInitiatorCall` and `RunCall` are in `platform/view`;
`Initiate`, `WrapContext` and `RunView` are in
`platform/view/services/viewservice`.

- `Initiate(context, view)`: Shortcut for initiating a new protocol
- `AsResponderCall(context, session, func)`: Temporarily act as a responder
- `AsInitiatorCall(context, initiator, func)`: Temporarily act as an initiator
- `RunCall(context, func)`: Execute a function as a view
- `WrapContext(ctx, viewCtx)`: The view context `viewCtx` with `ctx` as its Go
  context; `WrapContext(ctx, viewCtx).RunView(v)` runs `v` in a child context
  under `ctx`. It panics if `viewCtx` is not a context the view manager
  created, or one derived from it.
- `RunView(ctx, viewCtx, view, opts...)`: Run a view in a goroutine, in a child
  context of `viewCtx` under `ctx`, or in `viewCtx` itself under `ctx` with
  `WithSameContext()`. `viewCtx` must be a context the view manager created,
  or one derived from it; otherwise, and when the view fails, `RunView` logs an
  error.

## Error handling

### Error callbacks

Contexts support registering error callbacks via `OnError(callback)`:

- Callbacks are invoked when a view execution fails or panics
- Callbacks are invoked in registration order
- Callbacks are protected by panic recovery
- Useful for resource cleanup (closing files, releasing locks, etc.)

### Cleanup process

When a view execution fails:

1. `RunViewNow` catches the error or panic
2. Calls `context.Cleanup()` to invoke all error callbacks
3. Returns the error to the caller

When a context is disposed:

1. `Manager.DeleteContext` is called, or the last responder in a responder
   context releases it
2. Calls `context.Dispose()` to release resources
3. Closes each session instance the context holds, so a newer session with the
   same ID and party is not affected
4. Removes the context from the manager's map

### Panic recovery

All view executions are wrapped in panic recovery:

- Panics are caught and converted to errors
- Stack traces are logged
- Error callbacks are still invoked
- The error is returned to the caller

## Service provider

### Global services

The context has access to global services via `view.ServiceProvider`:

- Registered at the application level
- Shared across all contexts
- Retrieved via `context.GetService(type)`

### Local services

Each context has a local `ServiceProvider`:

- Scoped to the context
- Registered via `context.PutService(service)`
- Retrieved first before checking global services
- Useful for context-specific dependencies (e.g., web streams)

### Service resolution

When `GetService(type)` is called:

1. Check local service provider
2. If found, return it
3. If not found, check global service provider
4. Return error if not found in either

## Remote view API access control

The remote view API (gRPC and HTTP, see [View service over
HTTP](view-service-http.md)) passes every command through one
`viewservice.PolicyChecker`, on unary and stream calls alike. The server calls
it after validating the header and the binding to the client TLS certificate,
and before the replay check, so a refused command is not remembered as accepted.
The view SDK builds that checker from two parts:

1. `server.AccessControlChecker` accepts a command only if its creator is the
   node's identity or one of `fsc.view.remote.clients`, and its signature
   verifies under that identity. A command it refuses goes no further.
2. Every checker in the dig value group `fsc-view-policy-checkers` must then
   accept it. The first error refuses the command.

No group checker is registered by default, so every authenticated client may
call every view. An application narrows that by providing a `PolicyCheckerEntry`
from its module's `Install`. This one lets each creator call only the views listed
for it, refuses view calls from a creator it does not list (the node's own
identity included, so list it if local tools call views remotely), and lets
other commands through:

```go
// Creator identity (the header's serialized identity, the PEM certificate for an X.509 client,
// as a string) -> the views it may call.
type viewACL map[string][]string

func (a viewACL) Check(_ context.Context, _ *viewservicepb.SignedCommand, c *viewservicepb.Command) error {
	call := c.GetCallView()
	if call == nil {
		return nil // not a view call
	}
	if slices.Contains(a[string(c.GetHeader().GetCreator())], call.GetFid()) {
		return nil
	}
	return errors.Wrapf(view.ErrDenied, "view [%s] not allowed", call.GetFid())
}

type aclModule struct{}

func (aclModule) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Provide(func() viewsdk.PolicyCheckerEntry {
		return viewsdk.PolicyCheckerEntry{Checker: viewACL{ /* ... */ }}
	})
}
```

Rules for a group checker:

- `Command.Payload` is a oneof. A checker that governs only view calls lets
  commands with no `CallView` through; one that governs other command types
  handles them explicitly.
- dig does not keep the order of a group. Checkers must not depend on running
  before or after each other; since all of them must accept, their order does
  not change the outcome.
- A refusal wraps `view.ErrDenied`, which the view service counts as
  `requests_rejected` with reason `denied`. `errors.Is(err, view.ErrDenied)`
  holds only on the node: the client receives the error text in the response and
  reports it wrapped in `view.ErrViewExecutionFailed`.
- `Check` may be called concurrently. A command it accepts may still be refused
  by the replay check, so it must not assume an accepted command runs.
- `Check` runs under the context of the request. A checker that does I/O, such
  as reading an ACL store, passes that context on, so it stops when the client
  goes away.

The group is the supported extension point. A decorator of the
`viewservice.PolicyChecker` binding (`platform/view/services/viewservice`)
receives the SDK's checker and returns the one the view service uses instead, so
the access control checker runs only if the decorator calls it, and dig allows
one decorator of the binding per container.

### Concurrent commands

`fsc.view.remote.maxConcurrentRequests` bounds the commands the remote view API
runs at once, across gRPC and HTTP. The server takes a slot after the policy
check, so only authenticated callers hold one, and before the replay check, so a
command refused as busy can be sent again unchanged. A refused command ends with
gRPC `Unavailable` (HTTP `503`, WebSocket close `1013`) and is counted as
`requests_rejected` with reason `busy`. The bound is per node: one client can
hold every slot. See [configuration](../../../configuration.md).

## Integration with P2P service

The view service integrates with the P2P Service for handling incoming messages:

### P2P service responsibilities

1. **Message Reception**: Listens on the master session for incoming messages
2. **Responder Lookup**: Queries the registry for the appropriate responder view
3. **Context Creation**: Calls `Manager.NewResponderContext` to get or create a
   context
4. **View Execution**: Runs the responder view in the context
5. **Error Handling**: Sends error messages back to the initiator on failure
6. **Release**: Releases the context when the responder returns

The text sent is the raw error returned by the responder view (`err.Error()`),
forwarded unmodified via
`Session().SendError(context.WithoutCancel(viewCtx.Context()), ...)`. The
runtime does not inspect or filter it — deciding what information is safe to
disclose to a remote, potentially untrusted caller is the responder view's
responsibility, not the P2P service's. See the
[View API](../view-api.md#send-and-receive) for guidance on what responder views
should and shouldn't return as errors.

## Best practices

### View development

1. **Keep Views Focused**: Each view should have a single, well-defined purpose
2. **Use Sessions Wisely**: Cache sessions when possible, but be aware of their
   scope
3. **Handle Errors Gracefully**: Use `OnError` callbacks for cleanup
4. **Avoid Long-Running Operations**: Views should complete in a reasonable time
5. **Use Tracing**: Leverage the built-in tracing for observability

### Context management

1. **Always Dispose**: Ensure contexts are disposed when no longer needed
2. **Use Child Contexts**: For nested view executions or temporary role changes
3. **Register Services Locally**: Use local services for context-specific
   dependencies
4. **Avoid Context Leaks**: The manager tracks contexts; ensure they're deleted

### Session management

1. **Reuse Sessions**: Let the context cache and reuse sessions
2. **Close Explicitly**: Call `session.Close()` when done (or rely on context
   disposal)
3. **Handle Session Errors**: Sessions can fail; handle errors appropriately
4. **Understand Scoping**: Sessions are scoped by view and party

### Error handling

1. **Register Cleanup Callbacks**: Use `OnError` for resource cleanup
2. **Handle Panics**: The framework recovers panics, but avoid them when
   possible
3. **Log Errors**: Use the logger for debugging
4. **Return Meaningful Errors**: Provide context in error messages

## Configuration

The remote view API is configured under `fsc.view.remote`:

- `enabled`: serves the remote view API; off by default.
- `backends`: the transports it is served on, `grpc` (the `fsc.grpc` listener)
  and `web` (the HTTP binding on `fsc.web`).
- `timeout`: execution timeout of views called remotely (default 2m).
- `timeWindow`: how far a command's timestamp may be from the local clock
  (default 15m).
- `clients`: identities, besides the node's own, allowed to call views (see
  [Remote view API access control](#remote-view-api-access-control)).
- `maxMessageSize`: largest command the remote view API accepts.
- `maxConcurrentRequests`: most commands run at once (see
  [Concurrent commands](#concurrent-commands)).

The [configuration reference](../../../configuration.md) describes each key.

## Observability

### Metrics

The view service exports Prometheus metrics, among them:

- `fsc_view_viewservice_contexts`: Current number of active contexts (gauge)
- `fsc_shutdown_draining`: 1 while the node drains running views before it stops
  (gauge)
- `fsc_view_viewservice_p2p_rejections{reason}`: First P2P messages the node
  refused (counter)
- `fsc_view_viewservice_grpc_server_requests_rejected{reason}`: View API
  commands the server refused (counter)

The full list, with labels and operational notes, is in the
[Metrics catalog](monitoring_metrics.md).

### Tracing

The view service integrates with OpenTelemetry for distributed tracing:

- Each view execution creates a new span
- Spans include attributes: `view`, `initiator_view`, `success`
- Spans are linked to parent spans for nested view executions
- Trace context is propagated across network boundaries

### Logging

The view service uses structured logging:

- Debug logs for view lifecycle events
- Info logs for important state changes
- Error logs for failures and panics
- Context-aware logging with trace IDs

## Code references

| Component                          | File Path                                        |
| ---------------------------------- | ------------------------------------------------ |
| View Manager                       | `internal/view/viewservice/manager.go`           |
| View Context                       | `internal/view/viewservice/context.go`           |
| Context Factory                    | `internal/view/viewservice/context.go`           |
| Child Context                      | `internal/view/viewservice/child.go`             |
| View Registry                      | `platform/view/services/viewservice/registry.go` |
| Session Manager                    | `internal/view/viewservice/sessions.go`          |
| View Execution                     | `internal/view/viewservice/run.go`               |
| Service Provider                   | `internal/view/viewservice/sp.go`                |
| P2P Service                        | `internal/view/viewservice/p2p/service.go`       |
| Error Definitions                  | `platform/view/errors.go`                        |
| View service errors                | `platform/view/services/viewservice/errors.go`   |
| Remote view service (gRPC)         | `internal/view/viewservice/grpc/server/`         |
| Remote view service (HTTP binding) | `internal/view/viewservice/web/`                 |

## Related documentation

- [View service over HTTP](./view-service-http.md) - The view service's HTTP
  binding
- [Communication Service](./comm/readme.md) - P2P communication layer
- [Programming model guide](../programming-model.md) - How to write views
- [View API](../view-api.md) - The contracts of views, contexts and sessions
- [Configuration Guide](../../../configuration.md) - FSC configuration reference
