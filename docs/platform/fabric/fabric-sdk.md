# The Fabric SDK

This is the `Fabric SDK` stack:

![The Fabric SDK stack, top to bottom: the services for endorser transactions
(services/endorser), state-based transactions (services/state), chaincode
(services/chaincode) and delivery (services/delivery); the Fabric API
(platform/fabric); the Driver API (platform/fabric/driver); and its two
implementations, the Fabric driver (driver: fabric, the default) and the
Chaguar driver of the Chaguar platform (driver: chaguar)](../../imgs/fabric-sdk.svg)

It consists of the following layers:

- `Services`: Services offer access to Fabric-specific functionality, such as
  transaction endorsement, state-based endorsement, the execution of Chaincode
  and block delivery.
- `Fabric API`: This API follows the same abstraction paradigm as the `View API`
  but provides Fabric-specific functionality to enable `FSC nodes` to
  communicate with Fabric. Even though this API is specific for Fabric, it
  abstracts away certain details when dealing with a specific Fabric version.
- `Driver API`: This API translates the `Fabric API` to a concrete driver
  implementation.
- `Driver Implementations`: The Fabric driver, for any Fabric version from v2
  on, and the Chaguar driver of the [Chaguar platform](../chaguar/README.md)
  (see [Fabric platform driver architecture](drivers.md)).

## Messages between nodes

The endorser views (`platform/fabric/services/endorser`) and the state views
(`platform/fabric/services/state`) exchange transactions, endorsement responses
and finality requests with other nodes. Their formats are versioned per session
through the `fabric` component (Fabric networks) and the `chaguar` component
(Chaguar networks); FSC supports version 2 of both, so a session with a node of
a release that supports only version 1 is refused (see
[Format negotiation](../view/services/comm/readme.md#format-negotiation)). A
node sends the version 2 forms on every session, and reads both: the senders do
not ask the session for its version, so a session that is not an FSC network
session, such as an in-process one, gets them too, although
`view.SessionVersion` reports version 1 on it. The messages are defined in
`internal/fabric/fabricpb/fabric.proto` (package `fsc.fabric.v1`) and
`internal/chaguar/chaguarpb/chaguar.proto` (package `fsc.chaguar.v1`); they only
gain fields, and `make buf-breaking` checks this.

| Message                                                                                                                                  | Version 1, read only                                                                                                        | Version 2, sent and read       |
| ---------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------- | ------------------------------ |
| Transaction, as `endorser.NewCollectEndorsementsView`, `NewParallelCollectEndorsementsOnProposalView` and the `state` send views send it | JSON of `Transaction.Bytes`                                                                                                 | protobuf `TransactionEnvelope` |
| Endorsement response                                                                                                                     | JSON array of marshaled `ProposalResponse`s, or a JSON object with the `ProposalResponses` for an endorsement on a proposal | protobuf `EndorsementResponse` |

A sender converts the transaction's JSON with `endorser.WireBytes` just before
it sends it, so hashing, storing and decoding on each node keep working on the
JSON, and a responder answers with an `EndorsementResponse`. A receiver reads
both forms, telling them apart by the first byte: `{` is JSON and `0x0a` is an
envelope (the tag of its `platform` field, which is never empty); any other
first byte is an error. An endorsement response that starts with `[`, `{` or `n`
is JSON, anything else is an `EndorsementResponse`. A transaction on a network
whose driver registers no transaction format has no envelope: it is sent, and
answered, as JSON.

### Collecting endorsements

`endorser.NewCollectEndorsementsView`, which `state.NewCollectEndorsementsView`
wraps, asks each party in turn for its endorsement and stops at the first one
that fails. Its error tells a caller whether the party was unavailable, so that
an application with several endorsers can try the next one. It matches, with
`errors.Is`:

| Failure                                                                                                  | Error                                                                                                                                                                                                                                            |
| -------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| The party rejected the session, for example because it drains, is busy, or has no responder for the view | the rejection's sentinel, such as `session.ErrDraining`, `session.ErrBusy` or `session.ErrUnknownView`, and `session.ErrRejected` (see [Error replies a node sends unasked](../view/services/comm/readme.md#error-replies-a-node-sends-unasked)) |
| The session closed before the party answered                                                             | `session.ErrClosed`                                                                                                                                                                                                                              |
| The party did not answer within a minute                                                                 | `context.DeadlineExceeded`                                                                                                                                                                                                                       |
| The view's context ended first                                                                           | the context's error                                                                                                                                                                                                                              |
| The transaction could not be sent, for example to a node that is down                                    | the send's error, such as a dial error wrapping `syscall.ECONNREFUSED`                                                                                                                                                                           |

An error reply that is not a rejection, and an endorsement that does not verify,
wrap none of these. A party whose responder failed with a refusal from
`session.NewRefusal` matches that refusal instead; see
[Refusals with a reason](../view/services/comm/readme.md#refusals-with-a-reason).
On WebSocket, a deadline of the view's context that passes during the handshake
of a new connection fails opening the session's stream, so the error wraps
`os.ErrDeadlineExceeded`, not the context's error.

A party's reply must hold at least one endorsement. Each must name the party, or
an identity bound to it, as endorser, verify with a provider added with
`Transaction.AppendVerifierProvider` or with the channel MSP, and carry the
transaction's results. `NewParallelCollectEndorsementsOnProposalView` applies
the same checks, except that its parties build the read-write set themselves:
each reply must carry the results of the first reply it accepted.

The view adds a party's endorsements to the transaction once the whole reply
passes, and this node's own as soon as it endorses. A failure does not remove
the endorsements added before it. A party that fails, which includes every
failure in the table above, adds nothing, so a caller that asks one party at a
time can pass the same transaction to another party. An endorsement already on
the transaction is not added a second time.

#### Several endorsers that each satisfy the policy

An application can spread its transactions over several endorser nodes,
without replicas or a load balancer, when any one of them satisfies the
namespace's endorsement policy, such as `OutOf(1, 'Org2MSP.member')`. Each
endorser is a separate FSC node, with its own identity and database. For each
transaction, the initiator endorses first: that signs the proposal the
endorsers endorse, and a transaction without that signature cannot be ordered.
It then asks one endorser at a time, each under a deadline of its own: it runs
the view on `WrapContext(ctx, viewCtx)` of `platform/view/services/viewservice`
with that deadline. When the endorser is unavailable, it asks the next one with
the same transaction. Unavailable means a rejection because the endorser drains
or is busy (`session.ErrDraining`, `session.ErrBusy`), a closed session, the
deadline (`context.DeadlineExceeded`, or `os.ErrDeadlineExceeded` during the
handshake), a refused connection (`syscall.ECONNREFUSED`), or a connection that
broke because the endorser died (`syscall.ECONNRESET`, `syscall.EPIPE`,
`io.EOF`, `net.ErrClosed`). Any other error, such as `session.ErrUnknownView`,
is not one that another endorser of the same application would avoid.

The session to an endorser the initiator gave up on stays open until the
initiator's view returns, and the initiator ignores a late reply on it. A
responder that runs after that has no session left to answer on, and its node
may process the transaction's block before the responder handles the request.

On Fabric, each endorser therefore registers the namespace it endorses for with
its channel's committer, `ch.Committer().ProcessNamespace(ns)`, before its node
processes the first block with a transaction of the namespace. The `Start` of
its SDK runs before delivery starts, so registering there covers every block.
Its committer then commits every transaction of the namespace from its block,
also one this endorser did not endorse, so its vault holds the writes of every
transaction of the namespace. A responder that opens a read-write set for a
committed transaction leaves it `Valid`.

A committer that does not process the namespace commits a transaction its node
has no record of only if another rule selects it: its node holds it `Busy` or
stored its envelope, or it reads a key whose name contains `initialized`. Such
an endorser's vault misses the writes of the transactions it did not take part
in. A transaction whose block it processed
before its responder marked the transaction `Busy` stays `Busy`: no later block
commits it, and a finality wait on it on that endorser does not end.

On Chaguar, every node reads statuses and state from the committer, and
`ProcessNamespace` has no effect.

The views in
[`integration/fabric/common/endorsers/views`](../../../integration/fabric/common/endorsers/views/views.go)
follow this pattern, and the `fabric-endorsers` and `chaguar-endorsers`
integration suites run it.

### The transaction envelope

A `TransactionEnvelope` carries what the receiver needs to pick the local
network and channel before it decodes the transaction:

- `platform`: the name of the sender's platform, `fabric` for Fabric and
  `chaguar` for Chaguar. It selects the format of `payload`. A node refuses an
  envelope that names `generic`, the name v0.32 and older nodes write for
  Fabric, as one of an unknown platform.
- `channel_genesis_hash` and `channel`: the channel key. The receiver routes the
  transaction to the local network that has a channel with this name and genesis
  hash, as it does for the key in a JSON transaction. Without a genesis hash it
  uses its default network.
- `network_hint`: the sender's name for its network, for logs only.
- `payload`: the transaction in the platform's format, a
  `fsc.fabric.v1.Transaction` for Fabric and a `fsc.chaguar.v1.Transaction` for
  Chaguar. Signed proposals and proposal responses are carried as marshaled
  messages. The bytes their signatures cover, and the signatures, are kept byte
  for byte: the `proposal_bytes` and `signature` of the signed proposal, and the
  `payload` and `endorsement` of each proposal response. The outer messages are
  marshaled again, so their bytes can differ from the ones the signer produced;
  no signature covers them.

Each platform owns its payload format: `internal/fabric/fabricpb` holds the
Fabric format and a registry (`RegisterTransactionFormat`), and
`internal/chaguar/chaguarpb` registers the Chaguar format in an `init` function.
A receiver refuses an envelope
whose platform has no registered format, whose `channel` differs from the
channel header of the signed proposal, or whose platform differs from the driver
of the network that decodes it.

The conversion is exact or fails. `fabricpb.EnvelopeFromJSON` refuses JSON it
cannot carry without loss: a field the transaction JSON does not have, trailing
data, a Fabric transaction type other than endorser transaction, and a
transaction without a txID. A transaction type that adds JSON fields of its own
to FSC's therefore fails to send. The proposal (`TProposal`) is not carried: the
receiver rebuilds it from the signed proposal.

### Finality requests

`endorser.FinalityViewFactory` builds a finality view from the JSON of
`endorser.Finality` or from a protobuf `FinalityRequest`; input whose first byte
is `{` is JSON, and any other input is a `FinalityRequest`. JSON with leading
whitespace is refused: the first byte of a `FinalityRequest`, `0x0a`, is also a
newline, so a client sends the JSON as `json.Marshal` gives it. A
`FinalityRequest` with a channel genesis hash also names the platform, and the
view routes it to the local network that has that channel, as for a received
transaction. Without a genesis hash it runs on the default network. This input
comes from a client, not from a session, so it is not versioned. The Go type
of `FinalityRequest` is internal: a Go client sends the JSON, and a client that
needs the protobuf form generates it from
`internal/fabric/fabricpb/fabric.proto`.

### Stored transactions and metadata

The endorse-tx store (`fsc_default_etx`), which `fabric.Vault.StoreTransaction`
and the endorser write and `LoadTransaction` reads, holds `TransactionEnvelope`s,
and JSON for the transactions that do not convert. The vault stores each state's
metadata as a protobuf `VaultMetadata`, and refuses metadata with a key that is
not valid UTF-8. It commits a key as Fabric does: a transaction that writes only
the key's value keeps its metadata, one that writes only its metadata keeps its
value, and a delete removes both, even when the transaction also writes the
metadata. Neither store opens before its contract step 2 has run, which converts
the JSON and gob rows that older releases wrote. Readers accept both forms.
Decode a loaded transaction with the network's transaction manager
(`fabric.TransactionManager.NewTransactionFromBytes`), which accepts both forms,
never with `json.Unmarshal`. See
[Schema migrations](../view/services/schema-migrations.md#contract-steps) for
the steps.
