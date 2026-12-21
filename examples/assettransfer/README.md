# Secured asset transfer on Fabric and Chaguar

The
[secured asset transfer](https://hyperledger-fabric.readthedocs.io/en/latest/secured_asset_transfer/secured_private_asset_transfer_tutorial.html)
is a Fabric sample: an organization owns an asset with private properties, and
sells it to another organization once both have agreed on a price. This example
runs it twice. First as the sample's chaincode, driven by FSC views. Then as FSC
views and the state service, with no business chaincode at all, on Fabric and
on Chaguar.

> [!NOTE]
> Read this example if you know Fabric chaincode and want to see what changes
> when the same business process runs as views. In the chaincode version the
> peers make every decision; in the view version the parties' own nodes build
> the transaction together, and an approver checks and endorses it. The views
> run unchanged on Fabric and Chaguar; only the topology and the SDK differ.

| Part                 | Where                                                                                                              |
| -------------------- | ------------------------------------------------------------------------------------------------------------------ |
| The chaincode        | [`chaincode/`](chaincode/)                                                                                         |
| Views that invoke it | [`ccviews/`](ccviews/)                                                                                             |
| The view version     | [`views/`](views/), [`states/`](states/), [`client/`](client/)                                                     |
| Networks and SDKs    | [`topology.go`](topology.go)                                                                                       |
| The specs            | [`chaincode_test.go`](chaincode_test.go), [`fabric_test.go`](fabric_test.go), [`chaguar_test.go`](chaguar_test.go) |

## The parties

The chaincode version has two organizations, Org1 and Org2, with one peer
each. alice is a client of Org1 and bob a client of Org2; each runs an FSC node
whose views call the chaincode through its own organization's peer. An asset
belongs to an organization, not to a person.

The view version has four FSC nodes:

- the issuer (Org3) creates assets;
- alice and bob (Org2) own, sell and buy them. They hold idemix credentials
  and create their transactions with anonymous identities;
- the approver (Org1) checks every transaction. The namespace's endorsement
  policy requires a signature from Org1, so no transaction reaches the ledger
  without the approver's signature.

The organizations do not line up between the versions: Org1 is alice's
organization in the chaincode version and the approver's in the view version.

## The chaincode version

The chaincode is the fabric-samples contract, run as a chaincode service from
the `fsc-cc/atsachaincode` image. Its operations, each called by a view in
[`ccviews/`](ccviews/):

- `CreateAsset` writes the public part of the asset (ID, description, owning
  organization) and puts the private properties, passed as transient data,
  into the creator's implicit collection. It then sets a state-based
  endorsement policy on the asset, so that from now on only the owning
  organization's peers can endorse a change to it.
- `ReadAsset` and `GetAssetPrivateProperties` read the public part and, for
  the owner's organization, the private properties.
- `ChangePublicDescription` updates the description; the chaincode refuses a
  client from another organization.
- `AgreeToSell` and `AgreeToBuy` store a price, passed as transient data, in
  the caller's implicit collection. Only the owner's organization may agree to
  sell. The ledger shows only the hash of each price.
- `TransferAsset` takes the private properties and the agreed price as
  transient data. It checks that the caller's organization owns the asset, that
  the properties match the hash in the owner's collection, and that the price
  matches the hashes of both the sell and the buy agreement. It then moves the
  private properties to the buyer's collection, deletes both prices, records a
  receipt for each side, and moves the asset and its endorsement policy to the
  buyer's organization.

The transfer needs the implicit collections of both organizations, so
[`ccviews/seller.go`](ccviews/seller.go) builds the endorsement itself,
broadcasts the transaction, waits until it is on the ledger, and checks that
the peers marked it valid. The other views use `chaincode.NewInvokeView` and
`chaincode.NewQueryView`, which do all of that in one call.

## The same process as views

Here no chaincode holds the rules. The parties build the transaction on their
own nodes, exchange it over FSC sessions, and the approver endorses it after
checking the rules of its command. Each step below is an initiator view and the
responder views it talks to; the
[programming model](../../docs/platform/view/programming-model.md) explains
views, sessions and responders. Each node keeps the states it has seen in its
vault, and the states the views write are defined in
[`states/states.go`](states/states.go): an `Asset` with an owner identity, and
an `AgreementToSell` and an `AgreementToBuy` per trade, each under a key
derived from the asset ID.

[`topology.go`](topology.go) wires the steps together. `addViewNodes`
registers each initiator view under a name the client calls, and on the other
nodes the responder that answers it: `AcceptAssetView` on alice and bob answers
`IssueView`, and `ApproverView` on the approver answers all four initiators.
The command name each view adds, such as `issue` or `transfer`, is the
contract with the approver, which picks its checks by that name.

### Issue

The issuer runs `IssueView` ([`views/issue.go`](views/issue.go)). It asks
alice's node for an identity to own the asset, adds an `issue` command signed
by itself and by that identity, reads the asset's key, and adds the asset as
output. The field `PrivateProperties` carries the tag `state:"hash"`, so the
ledger stores only its hash; the parties receive the value with the
transaction.

The read keeps an issue from replacing an asset. A read records the key's
version in the transaction, or no version if the key does not exist, and Fabric
and Chaguar both reject a transaction whose reads no longer match the ledger
when it commits. The approver refuses an issue unless it stores the asset under
the key of its ID and reads that key at no version. If the issuer's vault
already holds the ID, the approver refuses a second issue of it. Otherwise the
ledger rejects the second issue when it commits, as it does with the later of
two issues of a new ID in flight at once.

The issuer then collects three signatures. alice's node runs `AcceptAssetView`
([`views/accept.go`](views/accept.go)), which checks that the transaction
issues one asset owned by her. The approver runs `ApproverView`
([`views/approver.go`](views/approver.go)), which checks that the command
creates one asset under a key it reads as absent, that two different
identities signed it, and that the new owner is one of them.

### Agree to sell

alice runs `AgreeToSellView` ([`views/agree.go`](views/agree.go)). It reads
the asset's key, adds an `agreeToSell` command signed by her own identity, and
writes the agreement with `state.WithHashHiding()`: the ledger stores a hash of
the whole agreement, price included. The approver checks that the transaction
creates one agreement under the key of its asset, signed by its owner, and that
the owner owns the asset. alice builds the transaction, so the approver does not
take the asset's owner from it: it reads the asset from its own vault, and
requires the transaction to read the asset at the version it found there. If
the asset changes hands before the agreement commits, the ledger rejects the
agreement. While the approver's vault lags behind the seller's, the approver
refuses the agreement, and the seller tries again. The owner may replace her
agreement, to change the price; nobody else can.

### Agree to buy

bob runs `AgreeToBuyView` in the same file. He signs an `agreeToBuy` command
with his own identity and writes his agreement hash-hidden. The approver checks
the shape and the signature, as for an agreement to sell; anyone may agree to
buy.

### Transfer

alice runs `TransferView` ([`views/transfer.go`](views/transfer.go)). She asks
bob's node for the identity that will own the asset, adds her agreement to sell
and the asset as inputs with `state.WithCertification()`, checks that the
agreement sells this asset for its owner, writes the asset with its new owner,
and deletes her agreement.

Certification has the network vouch that an input is the committed value, so a
party cannot pass off a state that is not on the ledger. On Fabric the
endorsement of a small state-query chaincode does that; it holds no business
rules. On Chaguar it works differently (see
[Running the views on Chaguar](#running-the-views-on-chaguar)).

bob's node answers with `TransferResponderView`. It checks the certification of
both inputs, that the agreement to sell is for this asset and its owner, that
he is the new owner, and that the private properties did not change. Then it
adds his own agreement to buy as a certified input, checks that it names the
same asset, trade and price as the agreement to sell, and deletes it. Before
endorsing, he checks that the transaction alice returns still has the reads and
writes he checked.

alice checks the certification of bob's agreement, checks it against hers, and
collects the signatures of both owners and of the approver. The approver checks
that the transfer consumes the two agreements of the asset it moves, that the
outputs have the keys of the inputs, and that the old and the new owner both
signed.

```mermaid
sequenceDiagram
    accTitle: Transferring an asset
    accDescr: alice asks bob's node for the identity that will own the asset. She adds her agreement to sell and the asset as certified inputs, writes the asset with bob as owner and deletes her agreement, then sends the transaction to bob. bob checks it, adds his agreement to buy as a certified input, deletes it and sends the transaction back. alice checks bob's agreement against hers, signs, and collects the signatures of bob, who checks that his reads and writes are unchanged, and of the approver, which checks the transfer. Then alice has the transaction ordered and waits for finality.
    participant A as alice (seller)
    participant B as bob (buyer)
    participant P as Approver
    participant N as Fabric or Chaguar
    A->>B: Request the new owner's identity
    B-->>A: Identity
    Note over A: Certified inputs: agreement to sell, asset.<br/>Write the asset for bob, delete the agreement
    A->>B: Transaction
    Note over B: Check it, add his agreement to buy<br/>as a certified input, delete it
    B-->>A: Transaction back
    Note over A: Check bob's agreement against hers, sign
    A->>B: Transaction to sign
    B-->>A: Signature, if his reads and writes are unchanged
    A->>P: Transaction to sign
    P-->>A: Signature, after the transfer checks
    A->>N: Order it, wait for finality
```

`ReadAssetView` ([`views/read.go`](views/read.go)) reads an asset from a
node's vault and tells whether the node owns it; the specs use it to check the
owner after the transfer.

## Compared with the chaincode version

| Concern            | Chaincode                                                | Views                                                                 |
| ------------------ | -------------------------------------------------------- | --------------------------------------------------------------------- |
| Business rules     | in the chaincode, run by every endorsing peer            | in the views of each party, plus the approver's checks                |
| Ownership          | an organization (`OwnerOrg`), visible to all             | an FSC identity                                                       |
| Endorsement        | a state-based policy per asset: the owner's organization | one namespace policy: the approver's signature                        |
| Private properties | in the owner's implicit collection, hash on the ledger   | a hashed field; the parties pass the value along with the transaction |
| Prices             | in each side's implicit collection, hashes on the ledger | hash-hidden agreements                                                |
| The price match    | the chaincode compares the hashes                        | the buyer's and the seller's nodes compare the agreements             |
| Who talks to whom  | each client talks only to its peers                      | the parties' nodes talk directly over FSC sessions                    |

In the chaincode version every asset's public `OwnerOrg` says who owns it, and
the collection names name the organizations, so the ledger shows which
organizations trade. In the view version, the ledger holds hashes, alice and
bob create their transactions anonymously, and the details stay with the
parties that take part.

The two versions do not offer the same operations. The chaincode has reads
(`ReadAsset`, the private properties, the prices, the history) and
`ChangePublicDescription`; with views, each party reads its own vault and
nobody changes a description. The view version also has an issuer and an
approver. The chaincode version needs neither: any organization's client can
create an asset, and the peers enforce the rules.

## Running the views on Chaguar

`ChaguarTopology` in [`topology.go`](topology.go) builds a Chaguar network with
the same organizations, the same namespace policy and the same four nodes,
through the same `addViewNodes`. It deploys no chaincode, since Chaguar runs
none. On Fabric the namespace comes with the state-query chaincode, which also
answers the certification queries. On Chaguar the namespace is created with its
policy alone, and certification trusts the committed value the committer
returns (`state.TrustedReadCertifier`). The modules differ too: the Chaguar
nodes run the Chaguar module, which registers that certifier, and the Fabric
nodes run the Fabric module.

A Chaguar node reads state from the committer, which returns only the committed
value: a hash, for hash-hidden states. So each node stores the preimages of the
transactions it endorses, and reads an agreement or an asset's private
properties from that store.

The Chaguar specs run the flow twice: once with dlog idemix credentials on
FP256BN_AMCL, and once with Aries (BBS+) credentials on BLS12_381_BBS, set with
the `IdemixAries` field of the idemix organization. Fabric 3.1 orderers and
peers reject a channel configuration that holds an Aries Idemix MSP, so the
Fabric specs use dlog only.

## Limits

- The approver checks the shape of a transaction, its signatures and which
  states it consumes, not the business values. It accepts an issue from any
  node, does not look at the asset's fields, and leaves the price match to the
  buyer and the seller. A real approver would know who may issue and would
  check more.
- An agreement to buy is stored under the asset ID alone, so a bid replaces
  the previous bid for the same asset, whoever made it. If the new bid names
  another trade or price, the transfer fails. A real application keys a bid by
  its buyer or its trade.
- The approver reads every transaction it endorses, agreements included, so it
  sees the prices. Hash hiding keeps them off the ledger only.
- The owner of an asset is the identity a node hands out when asked for a
  recipient, here its default identity, so a node's assets share one owner
  identity on the ledger. A node that wants its assets to be unlinkable hands
  out a fresh identity for each.
- No payment changes hands; the agreed price is only checked.
- One approver is a single point of trust and of failure. The endorsement
  policy can require several approvers' signatures instead.

## Running the example

The suite runs as two targets, one per network. From the repository root, pass
an absolute `FAB_BINS` to every command; see
[Set `FAB_BINS`](../../docs/dev/development.md#set-fab_bins). The targets run
`ginkgo`, which `make install-tools` installs.

On Fabric, the target needs Docker, the Fabric binaries, the `ccenv` and
`baseos` images for the state-query chaincode, Postgres for the replica spec,
and the chaincode image. `install-fabric-bins` installs into
`FABRIC_BINARY_BASE`, whose `bin` directory is `FAB_BINS`:

```bash
make install-fabric-bins FABRIC_BINARY_BASE=/absolute/path/to/fabric
make pull-images-fabric pull-images-database chaincode-images
make examples-assettransfer FAB_BINS=/absolute/path/to/fabric/bin
```

It runs the chaincode flow, the view flow, and the view flow with replicas:
the issuer and bob run two replicas each, alice three, with alice and bob on
Postgres, and the transfer runs on a different replica of alice than the one
that agreed to sell. The view flow checks that the approver refuses a second
issue of the asset's ID, and that of two concurrent issues of a new ID exactly
one commits. It then tries a transfer at a buy price that does not match and
expects it to fail, transfers at the agreed price, and checks with
`ReadAssetView` that bob owns the asset. Last, it checks that the used
agreement cannot transfer the asset again, and that the approver refuses
alice's agreement to sell an asset she no longer owns. The run ends with
`Ran 3 of 4 Specs` and `Test Suite Passed`.

On Chaguar, the target needs Docker and the Chaguar tools and images:

```bash
make install-chaguar-tools pull-images-chaguar pull-images-database FAB_BINS=/absolute/path/to/fabric/bin
make examples-assettransfer-chaguar FAB_BINS=/absolute/path/to/fabric/bin
```

It runs the view flow and ends with `Ran 1 of 4 Specs`.

[Integration tests](../../docs/dev/integration-tests/README.md) describes the
harness and how to run a single target. The suite writes each node's `main`
package to `out/cmd/<node>/main.go`: it builds a node from its configuration,
installs the SDK, and registers the view factories and responders listed in
`topology.go`, which is what a node of your own does. The tests call each view
through the node's view service, the way an application does; see the
[view service](../../docs/platform/view/services/view-service.md) and its
[HTTP API](../../docs/platform/view/services/view-service-http.md), and the
[Fabric](../../docs/platform/fabric/README.md) and
[Chaguar](../../docs/platform/chaguar/README.md) platform pages.
