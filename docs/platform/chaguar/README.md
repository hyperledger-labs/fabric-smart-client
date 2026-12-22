# Chaguar platform driver

## Overview

The **Fabric Smart Client (FSC)** includes support for
[Chaguar](https://github.com/Chaguar/chaguar), available under
[`platform/chaguar`](../../../platform/chaguar). The platform's Go packages
and integration test targets are named `chaguar`.

The driver is named `chaguar`: a network selects it with `driver: chaguar` in
`core.yaml`, and `DriverName()` and `driver.ChannelKey.Platform` say `chaguar`.
A node with a network configured as `driver: fabricx`, the name of the driver up
to v0.31, fails at start with an error that says to set `driver: chaguar`. A
network with an empty or missing `driver` key gets the Fabric driver, so a
Chaguar network always names `chaguar`.

A node writes `chaguar` in the `platform` field of the transaction envelopes and
finality requests it sends and stores, and reads only `chaguar`: an envelope or
finality request that names `fabricx` is refused as one of an unknown platform.
The node refuses an endorse-tx store on which contract step 3 has not run. v0.32
binaries rename `fabricx` to `chaguar` in that step; this binary's step 3 fails
if a stored envelope or JSON transaction still names `fabricx`, and says to run
the step with v0.32.0 (see
[Contract steps](../view/services/schema-migrations.md#contract-steps)).

Every node publishes the component of the platform in the comm preamble as
`chaguar` (see
[Format negotiation](../view/services/comm/readme.md#format-negotiation)).

The Chaguar platform driver builds on the existing Fabric platform
implementation and replaces only the components necessary for Chaguar-specific
functionality, such as the transaction processing component.

## Application node

To use the Chaguar platform within an FSC application node, compose the view and
Fabric modules with the Chaguar [module](../../../platform/chaguar/sdk/sdk.go)
on top, which adds the Chaguar driver to the Fabric module:

```go
import (
	"log"

	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}
	cli.Execute(n, func() error {
		registry, err := viewservice.GetRegistry(n)
		if err != nil {
			return err
		}
		// register your views, for example:
		return registry.RegisterFactory("init", &MyInitiatorViewFactory{})
	})
}
```

### Configuration

The Chaguar services are configured under `fabric.<network>` in `core.yaml`:
the keys are listed in the
[node configuration reference](../../configuration.md), and
[Chaguar platform configuration](configuration.md) covers notification service
tuning and endpoint TLS.

## Use Chaguar from a view

Views use the same APIs on Chaguar as on Fabric: the transaction, endorsement
and finality views of
[`platform/fabric/services/state`](../../../platform/fabric/services/state) and
[`platform/fabric/services/endorser`](../../../platform/fabric/services/endorser),
and `fabric.GetDefaultChannel` and `fabric.GetChannel` to reach a channel. Start
with [Use Fabric from a view](../fabric/README.md#use-fabric-from-a-view) and
add `&chaguarsdk.Module{}` on top of the Fabric module. The Chaguar IOU example,
[`integration/chaguar/common/iou`](../../../integration/chaguar/common/iou),
runs the views of the Fabric IOU example unchanged. Notable differences:

- Finality comes from the committer's
  [notification service](#notification-service-transaction-finality), and the
  query service answers status lookups.
- `ch.ACLChecker().CheckACL` checks a signed proposal against the channel's
  policies; on Fabric it returns `driver.ErrNotImplemented`.
- `ch.Committer().ProcessNamespace` has no effect.
- The vault's query executor does not support range queries (`GetStateRange`);
  see [Listing states](#listing-states).

### Listing states

The committer's query service reads states by key, so `GetStateRange` fails and
a node cannot scan a namespace for, say, all open listings. An application that
needs such a list keeps an index of the keys and reads each key from the ledger.
There are two places to keep it.

#### On an endorser

A node whose endorsement the namespace policy requires sees every transaction
that writes the namespace before the transaction commits. While it validates a
transaction, before it endorses, it records the new keys in its local key-value
store. To answer a query it reads each recorded key back from the ledger and
skips the ones that no longer match: the transaction has not committed, or never
will, or the state has since changed or been deleted. The ledger stays
authoritative, and the index is only a list of keys to look at. The pattern has
limits:

- The policy must require that node's identity. If any one of several endorsers
  can sign, or several replicas endorse for the identity without sharing a
  store, each one sees only the transactions it endorsed.
- Only that node can answer, and other nodes reach it over a session.
- A node that misbehaves can leave states out of its answers or list keys that
  hold nothing, so whoever uses an answer reads each listed state itself. As a
  required endorser, the node can write states on its own anyway; the index adds
  only the power to hide states.
- A key whose transaction has not committed yet reads back as missing, just like
  a key whose state is gone. The node drops a key only once the transaction that
  wrote it is final and invalid, or the state it names is closed or deleted.

The [trading example](../../../examples/trading/README.md#1-browse) works this
way: the market endorses every listing, records its ID on a notice board in its
local store, and re-reads every listing before it answers a buyer. It never
drops a key, so its board grows for the life of the node.

#### On the ledger

A state at a well-known key holds the list, and every transaction that adds or
removes a state also updates it. Any node then gets the list with one read.
Every such transaction reads and writes that one key, so of two concurrent ones
the committer invalidates the second. The state also grows with the list, so
this suits a list that changes rarely. The endorsers check that every
transaction updates the list correctly; otherwise a writer can leave its state
off the list or drop another one.

## Transaction IDs

From v1.0.9 on, the orderer accepts a transaction only if its txID is
`ComputeTxID(nonce, creator)` over the nonce and creator of the envelope's
signature header. That header names an X.509 creator by the certificate ID its
channel MSP gives it, the digest under the MSP's
`IdentityIdentifierHashFunction` of the low-S certificate, and carries an Idemix
creator unchanged. FSC derives the txID over that encoding and asks the
channel's membership whether the creator's MSP is Idemix and what the
certificate ID is. `TransactionManager().ComputeTxID` returns the txID a
transaction will get. It fails, for example, while the channel has no
configuration in force, when the creator's MSP is not on the channel, or when
the creator's certificate is ECDSA-signed and does not chain to the MSP's CAs.
An FSC endorser refuses a transaction whose txID is derived any other way; see
[Fabric security](../fabric/security.md#data-received-from-peers).

## Notification service (transaction finality)

The notification service delivers realtime transaction finality events to FSC
application nodes. It maintains a persistent bidirectional gRPC stream to the
[Chaguar committer](https://github.com/Chaguar/committer)'s
`SidecarService` (`OpenNotificationStream`), which pushes notifications as
transactions are committed, invalidated, or timed out. The connection to the
committer is re-used and shared among all active listeners of a network, across
all its channels.

### API

Register through the channel's committer — `ch.Committer()`, the same API every
FSC driver exposes — and use:

- `AddFinalityListener(ctx, txID, listener)`: registers a `FinalityListener` whose
  `OnStatus` callback fires once when the transaction reaches finality. Only the
  first listener for a given txID triggers a subscription request to the
  committer; subsequent listeners for the same txID piggyback on it. After
  dispatch, all listeners for the txID are automatically removed. Registering
  the same listener instance twice for one txID is a no-op.
- `RemoveFinalityListener(ctx, txID, listener)`: unregisters a listener before
  delivery. Safe to call for unknown txIDs, unregistered listeners, and
  listeners already delivered to.

The `OnStatus` callback receives one of the validation codes of
[`platform/fabric/driver`](../../../platform/fabric/driver/committer.go):
`driver.Valid` (committed), `driver.Invalid` (rejected), or `driver.Unknown`
(undetermined / timeout).

The committer's manager is the notification-stream manager wrapped in a
`finality.ResolvingListenerManager`, which asks the query service before
subscribing. That is what makes registering for an _already final_ transaction
report its status instead of `Unknown`: the notification stream reports each
transaction once, so a subscription created after that point would never be
answered. The manager that `finality.ManagerProvider` returns skips that step: a
listener added to it for a transaction that is already final can get `Unknown`
once `requestTimeout` or `listenerTTL` passes. To get the status either way,
register through the channel's committer, or ask the query service first.

> [!WARNING]
> `OnStatus` implementations MUST observe `ctx.Done()` and return
> promptly, handing slow work to their own queue. At most `handlerWorkers`
> (default 16) callbacks run at once, and once every slot is held by a callback
> that does not return, finality notifications stop being delivered. See
> [notification service tuning](configuration.md#notification-service-tuning)
> for the failure mode and its log messages.

### Limitations

- **Reconnection keeps pending listeners**: when the stream breaks, the manager
  reopens it with jittered exponential backoff (100ms up to 10s) until the node
  shuts down. Listeners stay registered across the outage, and the new stream
  requests every pending txID again. `AddFinalityListener` during an outage
  succeeds; the transaction is requested once the stream is back. `listenerTTL`
  keeps running, so a listener waits at most `listenerTTL + sweepInterval`
  whether or not the stream recovers. Only node shutdown settles what is still
  pending, with `Unknown`. The committer reports only statuses that arrive after
  a subscription, so it answers a re-requested transaction that committed while
  the stream was down only as timed out, once `requestTimeout` passes. Once the
  channel's committer has wrapped it, the manager also asks the query service
  for the status of the pending transactions each time the stream fails or a
  connection attempt fails, and once a new stream has re-requested them; the
  attempts are spaced by the jittered backoff above. The manager is shared by
  all channels of the network, so this holds for every listener on it. A
  transaction the query service reports as committed or invalid is settled with
  that status, and with the query service's message if it gives one, without
  waiting for `requestTimeout`, even while the stream is still down. A stream
  that stops delivering without failing triggers no query until the gRPC
  keepalive (`keepalive` in the `notificationService` config, off by default)
  detects the dead connection and the stream fails; without keepalive, only
  `listenerTTL` bounds that wait. A query that fails, for instance because the
  committer is down altogether, is logged as a warning and retried on the next
  attempt, and `listenerTTL` still bounds the wait. A timed-out `Unknown` from
  the committer is still re-resolved from the query service.
- **Bounded handler concurrency**: at most `handlerWorkers` (default 16)
  callbacks run concurrently, for all channels of the network together, so a
  stuck listener on one channel delays delivery on all of them. A queue of
  `handlerQueueSize` (default 1000) buffers them. When every worker is busy and
  the queue is full, a transaction stays registered with the status the
  committer sent and is retried on the next sweep, so delivery is delayed rather
  than lost; see
  [notification service tuning](configuration.md#notification-service-tuning).
- **Shutdown does not wait on stuck handlers**: when the node shuts down,
  everything still registered is queued for settlement, the queue is closed so
  the workers finish the backlog, and the wait is abandoned after a single
  `handlerTimeout` — one deadline for the whole teardown, not one per listener.
  A callback still inside an unresponsive listener can outlive the manager, so a
  single bad listener cannot hang node shutdown; at most `handlerWorkers` such
  callbacks exist, since each occupies one worker. Listeners queued behind one
  are not settled — nothing can force such a callback to return.

### Configuration

The notification service is configured under
`fabric.<network>.notificationService`: its endpoints, their TLS,
`requestTimeout` and the handler pool settings. See
[notification service tuning](configuration.md#notification-service-tuning).

## Query service

The query service provides synchronous access to ledger state by connecting to
the [Chaguar committer](https://github.com/Chaguar/committer)'s
`Query` service over gRPC. It answers the vault's state reads, transaction
status lookups and channel configuration queries. It reads states by key only;
see [Listing states](#listing-states).

### Configuration

The query service is configured under `fabric.<network>.queryService`, with the
same endpoint and TLS settings as the notification service (see
[endpoint TLS](configuration.md#endpoint-tls)). Its `requestTimeout` is the
deadline of each attempt; a query that fails with `Unavailable` is retried once,
so it can take up to twice that.

## Several committers

An organization can run several committers, and a node lists every one of them
under `notificationService.endpoints` and `queryService.endpoints`. The node
dials every endpoint and uses the first one that is not failing, so when its
committer goes down it moves to another without a restart:

![An FSC node with its finality listeners, its ledger API (GetTransactionByID
and others) and its query service (transaction status, channel configuration).
The finality listeners and the ledger API connect to the first endpoint in
notificationService.endpoints that is not failing, the committers' sidecars; the
query service to the first one in queryService.endpoints, their query services.
The notification stream moves to another committer when it reconnects; ledger
and query calls that fail with Unavailable are retried once
elsewhere.](../../imgs/chaguar-committers.svg)

| Path                                                                                           | Endpoints                                                                                        | Moves                                                                   |
| ---------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------- |
| Queries (transaction status, channel configuration)                                            | `queryService.endpoints`                                                                         | after a call fails with `Unavailable`, retried once on another endpoint |
| Notification stream (finality)                                                                 | `notificationService.endpoints`                                                                  | when the stream reconnects                                              |
| Ledger API (`GetBlockByNumber`, `GetBlockNumberByTxID`, `GetTransactionByID`, `GetLedgerInfo`) | `notificationService.endpoints`; `GetTransactionByID` also asks the query service for the status | after a call fails with `Unavailable`, retried once on another endpoint |

A call made while every committer is down fails with the error of the last
attempt.

`GetTransactionByID` returns an error wrapping `driver.ErrTxNotFound` of
`platform/fabric/driver` only when the committer answers that it has no such
transaction. Any other failure, such as every committer being down or a timeout,
is returned as a failed query; when the committer answered, `status.Code`
recovers its gRPC code.

## Integration tests

The Chaguar integration tests run an orderer, the mock orderer or Arma, and one
committer per organization in containers.
[Chaguar committers in integration tests](../../dev/integration-tests/chaguar-committers.md)
covers the committer containers, their settings and an example topology.

## Channel configuration updates

A node picks up channel configuration changes, such as a new organization or new
orderer endpoints, by polling the query service; see
[Channel configuration updates](channelconfig.md).

## Additional resources

- Chaguar Repository: <https://github.com/Chaguar/chaguar>
- Chaguar Committer: <https://github.com/Chaguar/committer>
