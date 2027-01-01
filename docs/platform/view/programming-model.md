# Programming model guide

This guide explains how to build FSC applications around views, sessions,
identities, and platform services.

## What FSC applications look like

An FSC application is a Go program that embeds an FSC node, installs one or more
SDKs, registers views, and starts the node runtime.

At a high level:

1. Your application creates a node.
2. The application installs the SDKs it needs.
3. The application registers initiator and responder views.
4. A client or remote party triggers a view.
5. The view uses the runtime context to exchange messages, access services, and
   optionally interact with Fabric.

This model lets you write business protocols directly as Go code instead of
pushing all coordination into chaincode or external workflow engines.

## Core concepts

[Core concepts](../../core-concepts.md#design-key-ingredients) defines views,
identities and sessions, and the [View API](view-api.md) specifies their
contracts. This section shows how a view uses them.

### Views

A view is the unit of application logic in FSC.

A view implements a [`Call()`](../../../platform/view/view.go) method with
the general shape:

```go
type MyView struct{}

func (v *MyView) Call(viewCtx view.Context) (any, error) {
	// business logic
	return nil, nil
}
```

A view can act as:

- an **initiator**, which starts a protocol
- a **responder**, which reacts to a protocol started by another party
- a **child view**, executed from another view with
  [`RunView()`](services/view-service.md#view-context)

Views are intentionally application-focused. They should express the steps of a
business interaction: gather input, identify counterparties, exchange messages,
invoke platform APIs, validate results, and return an outcome.

For more detail on the runtime that creates and executes views, see
[View service](services/view-service.md).

### Context

Each running view receives a
[`view.Context`](services/view-service.md#view-context), which is the runtime
handle for interacting with the FSC platform.

The context gives access to:

- the local identity with [`Me()`](services/view-service.md#view-context)
- session management with [`Session()`](services/view-service.md#view-context)
  and [`GetSession()`](services/view-service.md#view-context)
- platform and application services with
  [`GetService()`](services/view-service.md#view-context)
- nested view execution with
  [`RunView()`](services/view-service.md#view-context)

In practice, the context is the main object your view uses to talk to the rest
of the runtime.

### Sessions

A session is a bidirectional communication channel between two FSC parties.

Sessions are how initiators and responders exchange protocol messages. The
initiator usually opens a session to a remote identity, and the responder
receives the matching session from the runtime.

Common usage pattern:

- initiator obtains a remote identity
- initiator opens a session with
  [`GetSession()`](services/view-service.md#view-context)
- initiator sends a message
- responder reads from [`Session()`](services/view-service.md#view-context)
- responder replies on the same session

A session is identified by the caller view's type and the remote party, so a
later `GetSession()` for the same pair, in the same protocol run, returns the
same session while it is open. That lets a protocol exchange messages and then
collect an endorsement over one session (see
[Reusing a session for endorsement](#reusing-a-session-for-endorsement)).

### Identities

Identities represent parties in the FSC network.

A view typically does not hardcode transport endpoints. Instead, it resolves or
retrieves an identity and uses that identity when opening sessions or invoking
higher-level APIs.

The example in
[`integration/fsc/stoprestart/initiator.go`](../../../integration/fsc/stoprestart/initiator.go)
uses the identity service to resolve the party named `bob`, then opens a
session to that identity.

### Services

FSC uses a service-oriented runtime.

Views can retrieve services from the context using
[`GetService()`](services/view-service.md#view-context). These services can be:

- FSC runtime services
- platform services from View, Fabric, or Chaguar
- application services registered by your node

This keeps business logic decoupled from concrete wiring and storage details.

For persistence-related service boundaries, see
[Runtime DB access](services/runtime-db-access.md),
[Database layout](services/database-layout.md), and
[Database drivers](services/db-driver.md).

## Application structure

A typical FSC application has these pieces:

- a node entrypoint
- SDK installation
- view registration
- initiator views
- responder views
- optional application services
- optional Fabric integration

At startup, the application creates a node and installs one SDK composed from
the platform modules it needs.

A minimal node structure looks like this:

```go
package main

import (
	"log"

	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}

	cli.Execute(n, func() error {
		registry, err := viewservice.GetRegistry(n)
		if err != nil {
			return err
		}

		// Clients start the Initiator view under the name "init".
		if err := registry.RegisterFactory("init", &InitiatorViewFactory{}); err != nil {
			return err
		}
		// Sessions opened by another node's Initiator view start a Responder view here.
		return registry.RegisterResponder(&Responder{}, &Initiator{})
	})
}
```

`Initiator`, `Responder` and `InitiatorViewFactory` are the views of the
sections below. The node runtime is provided by
[`node.New`](../../../node/node.go), and
[`cli.Execute`](../../../node/cli/execute.go) runs the command line. Its setup
function runs on `node start` once the SDK is installed and before the node
accepts sessions or view calls, so every view it registers is there for the
first one.

If the application also needs Fabric capabilities, it adds the Fabric module to
the same `Compose` call, as
[Use Fabric from a view](../fabric/README.md#use-fabric-from-a-view) shows. For
Chaguar, see
[Use Chaguar from a view](../chaguar/README.md#use-chaguar-from-a-view).

For node startup configuration, see
[View platform configuration](configuration.md) and
[Shared node configuration](../../configuration.md).

## Initiator and responder pattern

The most important programming pattern in FSC is the initiator/responder pair.

### Initiator responsibilities

An initiator view typically:

1. receives input
2. resolves the remote party
3. opens a session
4. sends one or more messages
5. waits for replies
6. validates the result
7. returns an application outcome

Simplified from
[`integration/fsc/stoprestart/initiator.go`](../../../integration/fsc/stoprestart/initiator.go),
the pattern is:

```go
type Initiator struct {
	party string // label of the party to ping, such as "bob"
}

func (i *Initiator) Call(viewCtx view.Context) (any, error) {
	idService, err := id.GetService(viewCtx)
	if err != nil {
		return nil, err
	}
	responder := idService.Identity(i.party)

	session, err := viewCtx.GetSession(viewCtx.Initiator(), responder)
	if err != nil {
		return nil, err
	}

	if err := session.Send(viewCtx.Context(), []byte("ping")); err != nil {
		return nil, err
	}

	// Wait at most a minute for the reply, and stop at once if the view context ends.
	reply, err := commsession.ReadMessage(viewCtx.Context(), session, time.Minute)
	if err != nil {
		return nil, err
	}
	return string(reply), nil
}
```

`commsession` is `platform/view/services/comm/session`. `ReadMessage` returns an
error reply from the responder as an error.

For a more complete example with error handling, timeouts, and message
validation, see the
[stoprestart integration test](../../../integration/fsc/stoprestart/initiator.go).

This shows the essential mechanics:

- resolve a remote identity
- open a session
- send data
- receive the response

### Responder responsibilities

A responder view typically:

1. receives the session created by the initiator
2. reads the incoming message
3. performs local business logic
4. sends back a response or status

The responder pattern is:

```go
type Responder struct{}

func (*Responder) Call(viewCtx view.Context) (any, error) {
	// Wait for the first message, at most 30 seconds or until the view context ends.
	session, payload, err := commsession.ReadFirstMessage(viewCtx)
	if err != nil {
		return nil, err
	}
	if string(payload) != "ping" {
		// Tell the initiator, which otherwise waits for a reply that never comes.
		if err := session.SendError(viewCtx.Context(), []byte("expected ping")); err != nil {
			return nil, err
		}
		return nil, errors.Errorf("expected ping, got %s", payload)
	}

	if err := session.Send(viewCtx.Context(), []byte("pong")); err != nil {
		return nil, err
	}
	return "OK", nil
}
```

For a more complete example with error handling and timeouts, see the
[stoprestart integration test](../../../integration/fsc/stoprestart/responder.go).

The responder does not create the session. It consumes the session associated
with the incoming protocol request.

A message payload is input from the remote party. The transport authenticates
who sent it, as `Session().Info().Caller`, but not what the payload claims. A
responder that acts on a claim in the payload, such as an identity the caller
says it owns, must check that claim against `Caller` (see
[Binding identities a caller claims](#binding-identities-a-caller-claims)).

By default, any node that the transport authenticates can start any registered
responder. To limit a responder to the nodes it expects, register it with an
authorizer (see [Authorizing responders](#authorizing-responders)). A responder
registered under a [protocol name](#protocol-names) stays reachable when its Go
types are renamed.

For more details on initiator/responder dispatch and responder registration, see
[View service](services/view-service.md).

### Reusing a session for endorsement

A protocol often exchanges a few messages with a party and then has the party
sign a transaction. Both steps can run over one session.

`GetSession(caller, party)` keeps the sessions it opens in the context of the
view that started the protocol, keyed by the Go type of `caller` and the party.
Child views started with `RunView()` share that context. While a session is
open, a later call with the same caller type and party returns it, from the same
view or from a child view. A closed session is replaced by a new one. The
caller's type also tells the party which responder to start: the one registered
for that type, or for the [protocol name](#protocol-names) it declares.

A responder can run a child view as its own initiator with
`RunView(v, view.AsInitiator())`: `Initiator()` then returns `v`. The context
registers the session the responder received under `v` and the caller, so the
bundled views that `v` runs reach the caller over that session.

FSC's bundled views pass `viewCtx.Initiator()` as caller.
`state.NewCollectEndorsementsView`, for example, sends the transaction to each
party over `GetSession(viewCtx.Initiator(), party)`. As a result:

- A session the initiator opened with `viewCtx.Initiator()` as caller carries
  the transaction after the messages already exchanged on it.
- A session that a child view opened with itself as caller is a different
  session, which reached the responder registered for the child view.
  Endorsement collection does not use it.
- If the party has no session yet, endorsement collection opens one, which
  starts the responder registered for the initiator.

The responder handles both steps: after the last message of the exchange, it
waits for the transaction on its own session and signs it. The trade in the
[trading example](../../../examples/trading/README.md#2-negotiate) runs this way:
the buyer negotiates with the seller and then has it sign the swap over the
same session.

```go
// Initiator: negotiate with the seller, then collect its signature over the same session.
toSeller, err := commsession.NewJSON(viewCtx, viewCtx.Initiator(), seller)
// ... exchange messages on toSeller ...
_, err = viewCtx.RunView(state.NewCollectEndorsementsView(tx, me, seller))

// Responder: negotiate on its session, then sign the transaction it receives on it.
toBuyer := commsession.NewJSONFromContext(viewCtx)
// ... exchange messages on toBuyer ...
tx, err := state.ReceiveTransaction(viewCtx)
_, err = viewCtx.RunView(state.NewEndorseView(tx))
```

The [trading example](../../../examples/trading/views/trade.go) uses both kinds
of session. `BuyView` first browses the market in a child view, `BrowseView`,
which opens its session with itself as caller and so reaches the market's
`BoardView`. It then negotiates with the seller over a session opened with
`viewCtx.Initiator()` as caller, and collects the seller's signature on the swap
over that session. `SellerView` negotiates, receives the swap with
`state.ReceiveTransaction` and signs it. The market endorses the swap too: it
has no session under `BuyView` yet, so endorsement collection opens one, which
starts the market's `MarketView`. The responder registrations are in
[`topology.go`](../../../examples/trading/topology.go).

## View factories and registration

Views are often created through factories so that FSC can instantiate them from
external input.

A simple factory pattern looks like this:

```go
type InitiatorViewFactory struct{}

func (i *InitiatorViewFactory) NewView(in []byte) (view.View, error) {
	return &Initiator{party: string(in)}, nil
}
```

Factories are useful when:

- a view is started remotely through an API or CLI
- the runtime needs to deserialize input
- you want a clean separation between transport input and view construction

Responder views are registered against the initiator type so the runtime knows
which responder to launch when a session arrives.

Registration happens during node startup inside the setup function passed to
[`cli.Execute`](../../../node/cli/execute.go).

## Build, run and call your node

An FSC application is a Go module that depends on FSC:

```bash
go get github.com/hyperledger-labs/fabric-smart-client@latest
```

Use the latest release tag. These pages describe `main`, which can contain
changes that are not released yet.

Put the `main.go` of [Application structure](#application-structure) in the
module, with the views it registers, and build it:

```bash
go build -o mynode .
```

Each node needs a `core.yaml`, its identity and TLS material, and the addresses
of the nodes it talks to. The `Initiator` above needs a second node, `bob`, that
runs the `Responder` and is listed under `fsc.endpoint.resolvers`.
`fsccli artifactsgen gen` generates all of this from a topology file, with one
directory per node under `fsc/nodes/` (see the
[FSC CLI reference](../../reference/fsc-cli.md#artifactsgen)). For a topology
written in Go, a small `main` around nwo's `network.NewCmd` does the same (see
[Generating a network to run nodes by hand](../../dev/integration-tests/authoring.md#generating-a-network-to-run-nodes-by-hand)).

The binary is a command-line tool. `node start` starts the node and keeps it
running until it receives `SIGINT` or `SIGTERM`. The node reads its `core.yaml`
from the directory that `FSCNODE_CFG_PATH` names; without it, from the current
directory, then from `/etc/hyperledger-labs/fabric-smart-client-node`:

```bash
FSCNODE_CFG_PATH=/etc/mynode ./mynode node start
```

The other commands and the exit codes are in the
[Node CLI reference](../../reference/node-cli.md), and every `core.yaml` key is
in [Shared node configuration](../../configuration.md).

A client starts a view by the name it was registered under with
`RegisterFactory`, through the remote view API. The node serves that API only
when `fsc.view.remote.enabled` is `true`, on the transports
`fsc.view.remote.backends` lists, and it accepts only commands signed by the
node's own identity or by one listed in `fsc.view.remote.clients` (see
[Remote view API access control](services/view-service.md#remote-view-api-access-control)).
The Go client in `platform/view/services/viewservice/client` calls the `init`
view of the node above:

```go
caPEM, err := os.ReadFile("tls/ca.crt") // the CA of the node's TLS certificate
if err != nil {
	return nil, err
}
signer, err := client.NewX509SigningIdentity("client/cert.pem", "client/key.pem")
if err != nil {
	return nil, err
}
tracerProvider, err := tracing.NewProviderFromConfig(context.Background(), tracing.Config{Provider: tracing.None})
if err != nil {
	return nil, err
}
c, err := client.NewClient(&client.Config{
	ConnectionConfig: &grpcconn.ConnectionConfig{
		Address: "localhost:20000", // fsc.grpc.address
		TLS:     grpcconn.SecureOptions{UseTLS: true, ServerRootCAs: [][]byte{caPEM}},
	},
}, signer, tracerProvider)
if err != nil {
	return nil, err
}
ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
defer cancel()
res, err := c.CallView(ctx, "init", []byte("bob"))
```

The context bounds the call: once it ends, `CallView` returns an error that
matches the context's error with `errors.Is` and has its gRPC status
(`status.Code` returns `Canceled` or `DeadlineExceeded`), over gRPC and HTTP.
`StreamCallView(ctx, fid, input)` opens a stream to the view instead, and its
context bounds the whole stream, so keep it alive until the stream's `Result`
returns.

If the node requires client certificates (`clientAuthRequired`), also set
`Certificate`, `Key` and `RequireClientCert` in `grpcconn.SecureOptions`.

`grpcconn` is `platform/view/services/grpcconn` and `tracing` is
`platform/view/services/tracing`.
[View service over HTTP](services/view-service-http.md) describes the HTTP
transport of the same client, and `fsccli view` calls a view from the shell (see
the [FSC CLI reference](../../reference/fsc-cli.md#view)).

## Running child views

Large business protocols are easier to maintain if they are split into smaller
views.

A parent view can call another view using
[`RunView()`](services/view-service.md#view-context). This is useful when you
want to separate:

- identity lookup
- validation
- data collection
- transaction assembly
- finality waiting
- persistence updates

A good rule is that each view should represent a meaningful step in a business
protocol, not just a random helper function.

## Accessing runtime and application services

For reusable application logic, prefer services over duplicating wiring inside
every view.

Patterns that work well:

- expose application state through a service
- retrieve the service from the context
- keep SQL and backend details behind the service boundary
- let the service use FSC persistence or Fabric APIs internally

This aligns with the service-oriented model described in
[`view-service.md`](services/view-service.md).

## Where Fabric fits

The View platform provides the programming model for distributed protocols. The
Fabric platform adds ledger-facing capabilities on top of that model.

In practical terms:

- use the View platform to coordinate parties
- use the Fabric platform when the protocol must read state, endorse, submit, or
  observe transaction finality

The architecture summary in [`core-concepts.md`](../../core-concepts.md)
describes this split: the View platform handles orchestration, while the Fabric
platform provides Fabric-aware APIs such as state, vault, transaction, and
finality services.

## Recommended design style

When writing FSC applications, prefer the following style:

### Keep views business-oriented

A view should describe a business interaction, not low-level infrastructure
mechanics.

Good examples:

- collect an approval from another party
- exchange and validate transaction parameters
- submit a transaction and wait for finality
- update local application state

Less ideal examples:

- embed raw database code in every view
- spread identity resolution logic across unrelated files
- mix transport, persistence, and domain logic in a single huge
  [`Call()`](../../../platform/view/view.go)

### Use services for reusable logic

If multiple views need the same logic, move it into a service and retrieve it
with [`GetService()`](services/view-service.md#view-context).

### Prefer explicit protocol steps

Protocols are easier to debug when the steps are clear:

- who starts
- who responds
- what message is sent
- what is validated
- what happens on timeout or error

### Treat identities as first-class inputs

Views should work in terms of FSC identities and business roles rather than raw
addresses.

## Error handling guidelines

Distributed protocols fail in real systems, so views should handle:

- session creation errors
- message send and receive failures
- timeouts
- invalid or unexpected replies
- downstream Fabric errors

A view waiting for a reply must also stop when its view context ends, which
happens when the caller cancels the view or its deadline expires. A view that
waits only on a timer keeps running until the timer fires, and so does the
responder on the other node, which learns that the protocol is over only when
the view closes its sessions. Here's an example of timeout handling with message
validation:

```go
ch := session.Receive()
select {
case msg := <-ch:
	if msg.Status == view.ERROR {
		return nil, errors.New(string(msg.Payload))
	}
	if string(msg.Payload) != "expected_value" {
		return nil, errors.Errorf("expected expected_value, got %s", string(msg.Payload))
	}
case <-viewCtx.Context().Done():
	return nil, viewCtx.Context().Err()
case <-time.After(1 * time.Minute):
	return nil, errors.New("timeout waiting for response")
}
```

`commsession.ReadMessage(viewCtx.Context(), session, timeout)` from
`platform/view/services/comm/session` does the same and returns the payload.
`commsession.ReadFirstMessage` also stops when the view context ends.

For complete examples, see:

- [`integration/fsc/pingpong`](../../../integration/fsc/pingpong/): source of a
  ping/pong protocol with timeout and validation
- [`examples/signedpingpong`](../../../examples/signedpingpong/README.md):
  symmetric message signing with `SessionInfo.LocalPKID` and
  `SessionInfo.RemotePKID`
- [`integration/fsc/stoprestart`](../../../integration/fsc/stoprestart):
  session handling across a responder restart
- [`integration/fabric/common/iou`](../../../integration/fabric/common/iou): a
  Fabric application with state management and endorsement collection

## Symmetric signing with session identity

In protocols where each party must sign its message and verify the counterpart's
signature, both identities — local and remote — can be resolved directly from
the session without additional parameters or out-of-band lookups.

`SessionInfo` exposes two complementary fields for this:

- `RemotePKID`: the public key identifier of the **remote** peer,
  cryptographically bound by the transport layer.
- `LocalPKID`: the public key identifier of the **local** node, the same value
  the remote peer sees as its `RemotePKID`.

A view uses the endpoint service to map either PKID to a full `view.Identity`,
then retrieves a signer or verifier from the sig service.

The transport already authenticates the remote peer, so a signature is worth
something only as a proof the receiver can show to others later. Sign a
statement bound to the session rather than the bare text: a tag naming the
message, the session ID, the signer's and the verifier's PKIDs, and the text,
each after its length. The verifier rebuilds the statement from its own
session, never from the message. In the snippet, `statement` stands for such
an encoding; error handling is left out:

```go
endpointSvc, err := endpoint.GetService(viewCtx)
sigSvc, err := sig.GetService(viewCtx)
info := session.Info()

// Resolve own identity and sign a statement bound to this session.
localID, err := endpointSvc.GetIdentity("", info.LocalPKID)
signer, err := sigSvc.GetSigner(localID)
signature, err := signer.Sign(statement(tag, info.ID, info.LocalPKID, info.RemotePKID, text))

// Resolve the remote identity and verify the statement rebuilt from this session.
remoteID, err := endpointSvc.GetIdentity("", info.RemotePKID)
verifier, err := sigSvc.GetVerifier(remoteID)
err = verifier.Verify(statement(tag, info.ID, info.RemotePKID, info.LocalPKID, text), signature)
```

Both sides of the protocol apply the same pattern — the initiator's `LocalPKID`
equals the responder's `RemotePKID` for the same session, and vice versa. This
makes the logic symmetric and avoids hardcoding identity references in either
view.

For a complete example of this pattern, with the encoding in `statement.go`
and replay checks, see
[`examples/signedpingpong`](../../../examples/signedpingpong/README.md).

## Signatures by an identity named in a message

The transport authenticates the remote peer of a session, so a signature by the
identity that `Session().Info().RemotePKID` resolves to, which a responder also
finds in `Session().Info().Caller`, comes from that peer. An identity named
inside a message has no such guarantee, because the sender chose it. Examples
are a responder that checks a signature by an identity the message names, and an
approver that checks a co-signer's signature the initiator forwarded. A valid
signature by such an identity shows only that someone holds its key.

The sig service cannot tell a known party from a made-up one.
`sig.Service.GetVerifier` and `sig.Service.LookupVerifier` return a verifier for
any identity a registered deserializer accepts, and the x509 deserializer of
the view platform accepts any PEM-encoded ECDSA or ML-DSA public key or
certificate without checking it against a CA. A sender can generate a key,
sign with it, and name that key as the co-signer. `fabric.SignerService`
behaves the same for x509 identities: it does not validate them against an
MSP.

Before trusting a signature by an identity named in a message:

1. Check that the identity belongs to the node the protocol expects in that
   role, with `endpoint.Service.IsBoundTo(ctx, named, expected)`. It holds if
   `named` is an identity of the expected node's resolver (its ID, an alias, or
   an identity registered with it) or an identity the binding store binds to
   that node. Binds require proof of ownership, as
   [Identity bindings](security-model.md#identity-bindings) describes. If the
   role has no single expected node, check `named` against each node the
   application allows, and exclude parties that must not take the role, such as
   the sender itself.
2. Get the verifier for the named identity with `LookupVerifier`, which does not
   cache a verifier it deserializes. `GetVerifier` keeps it in the bounded cache
   of `fsc.sig.cache.size`, so identities a remote party chooses would evict the
   verifiers the node uses.

A successful `endpoint.Service.GetResolver` is not such a check on its own: it
also matches a resolver's name, aliases, addresses and PKI ID, none of which is
an identity of the node.

In this snippet `named` is the identity in the message and `expected` an
identity of the node the protocol expects; error handling is left out:

```go
endpointSvc, err := endpoint.GetService(viewCtx)
sigSvc, err := sig.GetService(viewCtx)

if !endpointSvc.IsBoundTo(viewCtx.Context(), named, expected) {
	return errors.Errorf("[%s] is not the expected party", named)
}
verifier, err := sigSvc.LookupVerifier(named)
err = verifier.Verify(statement, signature)
```

The approver of the EVM IOU example accepts any known node except the borrower
as the lender; see `checkLenderID` in
[`examples/evmiou/iou/views/fsc.go`](../../../examples/evmiou/iou/views/fsc.go).
It finds the lender's node with `GetResolver`, which is enough there only
because the signature check that follows rejects a name or an address: neither
deserializes to a verifier.

## Suggested development flow

A practical way to build an FSC application is:

1. define the business protocol in terms of initiator and responder roles
2. model each role as a view
3. decide what data must be exchanged over sessions
4. move reusable logic into services
5. add Fabric integration only where ledger interaction is needed
6. register views during node startup
7. test the protocol end to end with integration tests

## Advanced topics

These sections cover the details of responder authorization, protocol names,
format versions and claimed identities.

### Authorizing responders

By default, any node that the transport authenticates can start any registered
responder. A responder registered with an authorizer runs only for the nodes the
authorizer accepts. `view.AllowIdentities` admits a fixed set of nodes:

```go
import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// alice and bob are the FSC node identities that may start the responder.
registry, err := viewservice.GetRegistry(sp)
if err != nil {
	return err
}
err = registry.RegisterResponderWithOptions(
	&Responder{}, &Initiator{},
	viewservice.WithAuthorizer(view.AllowIdentities(alice, bob)),
)
```

It compares identities in the form `id.CanonicalIdentity` gives, so a
certificate read in another PEM encoding still matches, and it refuses every
other caller, an empty one included. Any other policy implements
`view.ResponderAuthorizer`, or wraps a function in `view.AuthorizerFunc`. This
one admits every node of one organization, which it reads from the endpoint
resolver of the caller:

```go
import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

endpoints, err := endpoint.GetService(sp)
if err != nil {
	return err
}
registry, err := viewservice.GetRegistry(sp)
if err != nil {
	return err
}
err = registry.RegisterResponderWithOptions(
	&Responder{}, &Initiator{},
	viewservice.WithAuthorizer(view.AuthorizerFunc(func(ctx context.Context, caller view.Identity) error {
		r, err := endpoints.GetResolver(ctx, caller)
		if err != nil || r.GetOrganization() != "org1" {
			return errors.Wrapf(view.ErrDenied, "node [%s] is not in org1", caller)
		}
		return nil
	})),
)
```

A resolver has an organization only when its entry in `fsc.endpoint.resolvers`
names one (see [Node configuration](../../configuration.md)). The example
refuses a caller it finds no resolver for: an error that does not wrap
`view.ErrDenied` would count as a failure of the authorizer instead.

`caller` is the FSC node identity the transport authenticated, the same identity
the responder later sees as `Session().Info().Caller`. The P2P service calls the
authorizer for every first message of the protocol, before it creates the view
context or session, with a context that times out after 5 seconds. The
authorizer must return once that context is done: the P2P service does not
abandon a call that ignores it. An error wrapping `view.ErrDenied` refuses the
caller with the reply `unauthorized: caller may not start this view`; any other
error, a timeout, a panic, or a sender whose identity the node cannot resolve
gives `authorizer_error: authorizer failed`. The authorizer's own error text
never reaches the caller. A running check holds a responder slot of the caller,
counted against both `fsc.p2p.maxRespondersPerPeer` and `fsc.p2p.maxResponders`,
so keep it fast.

The authorizer decides who may start the responder. It does not check the
payload: the responder must still validate every message it receives, as
[Responder responsibilities](#responder-responsibilities) describes.

Each initiator of a responder has its own authorizer, so a responder registered
for several initiators needs an authorizer on each of them: an initiator
registered without one lets any node start the responder. A later registration
for the same initiator without `WithAuthorizer`, for example a default
registration by a library, keeps the authorizer; one with `WithAuthorizer`
replaces it.

### Protocol names

A peer finds a responder by the Go type path of the initiator view
(`view.GetIdentifier`), so moving or renaming an initiator type breaks peers
that run the previous release. A protocol with a stable name does not depend on
the type path. The initiator view declares the name by implementing
`view.ProtocolView`, and the responder registers for it with `WithProtocol`:

```go
// Protocol implements view.ProtocolView.
func (*Initiator) Protocol() (component, name string) { return "iou", "create" }

registry, err := viewservice.GetRegistry(sp)
if err != nil {
	return err
}
err = registry.RegisterResponderWithOptions(
	&Responder{}, &Initiator{}, viewservice.WithProtocol("iou", "create"),
)
```

A session opened with `GetSession(caller, party)` states the name `caller`
declares on its messages. FSC's bundled views (endorsement, finality, recipient
exchange) pass `viewCtx.Initiator()` as caller, so they open sessions under the
application's protocol. The responder node looks the name up first, then the
type path, so an initiator that declares no name, or one of an older release,
still reaches a responder registered for its type. Both parts of the name match
`[a-z0-9-]+`. Names and type paths are kept apart: a type path that happens to
look like a name is never found as one. A name belongs to one initiator:
registering it for another initiator fails. A later registration for the same
initiator without `WithProtocol` keeps the name and its authorizer; one with
another name releases the old name.

### Versions of a protocol's formats

Nodes of different releases use, per session, the highest version of each
component's formats that both support (see
[Format negotiation](services/comm/readme.md#format-negotiation)). An
application that changes the format of its own messages registers a component
with the range it supports, when its SDK is built or in `main`, before the node
starts:

```go
// preamble is platform/view/services/comm/preamble
preamble.RegisterComponent("iou", preamble.Range{Min: 1, Max: 2})
```

Registering before the node starts lets `node version` and `node peers --check`,
which start no node, report the component too. A name registered twice,
including one of FSC's (`view`, `fabric` and `chaguar`), panics.

A view reads the version of its session before it encodes a message, and the
receiving side reads it before it decodes:

```go
v, err := view.SessionVersion(viewCtx.Context(), session, "iou")
if err != nil {
	return nil, err // no version both nodes support
}
```

The version holds for the whole session. A session that is not an FSC network
session, such as an in-process one or an application's wrapper that hides the
FSC session, uses version 1.

### Binding identities a caller claims

A responder binds a remote identity in the endpoint service only after the
caller has proved it controls the identity. The FSC recipient views do this with
a signed proof. Applications with their own recipient exchange can reuse the
same proof: `state.SignRecipientProof` and `state.VerifyRecipientProof`
(`platform/fabric/services/state/proof.go`) sign and check it, and
`endpoint.Service.BindProven` binds the verified identity to the caller's node
identity. See
[Recipient proof of ownership](../fabric/security.md#recipient-proof-of-ownership).

## Related documentation

- [View API](view-api.md)
- [View SDK architecture](view-sdk.md)
- [View service](services/view-service.md)
- [View platform configuration](configuration.md)
- [Fabric platform](../fabric/README.md) and
  [Chaguar platform](../chaguar/README.md)
- [Fabric SDK architecture](../fabric/fabric-sdk.md)
- [Core concepts](../../core-concepts.md)
