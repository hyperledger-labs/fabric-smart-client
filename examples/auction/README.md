# Sealed-bid auction on Chaguar

This example runs a sealed-bid auction between an auction house and three
bidders. Each party is an FSC node and runs its part of the auction as views.
The auction is recorded on a Chaguar ledger. While the auction is open, the
ledger holds only a hash of each bid. When it ends, the house publishes the
winning bid, and every bidder can check it against the hash.

> [!NOTE]
> What this example shows, compared with writing the same auction as
> chaincode:
>
> - There is no chaincode to deploy: the rules are Go code in the house's FSC
>   node.
> - Bids stay private without private data collections: a bid goes from the
>   bidder's node to the house's node in a session, and the ledger gets its
>   hash.
> - The bidder builds the bid transaction and signs it, and the house checks
>   and endorses it, in one exchange of views.
>
> The trade-off is a design choice of this example, not of FSC: the house is
> the only endorser and sees every bid. See
> [What the house can and cannot do](#what-the-house-can-and-cannot-do).

The scenario follows the Fabric sample [`auction-simple`][auction-simple], which
builds the same auction as chaincode. The
[comparison](#compared-with-the-chaincode-sample) at the end shows what changes
when the business process is written as views. For the programming model
itself, read the [Programming model guide][programming-model] first.

[auction-simple]:
  https://github.com/hyperledger/fabric-samples/tree/main/auction-simple
[programming-model]: ../../docs/platform/view/programming-model.md

## The parties

| FSC node                     | Organization | Role                                                       |
| ---------------------------- | ------------ | ---------------------------------------------------------- |
| `house`                      | `Org1`       | runs the auction; validates and endorses every transaction |
| `alice`, `bob` and `charlie` | `Org2`       | bid                                                        |

The network has one namespace, `auction`. Its endorsement policy requires
`Org1`, so the house's FSC node is the only endorser: it plays the part of the
chaincode, and its checks are Go code in a view. [`topology.go`](topology.go)
describes the network and registers each node's views. The integration test
harness, `nwo`, builds the Chaguar network and each node's configuration from
it, so the example has no configuration files of its own.

## The protocol

| Step   | Started by | Answered by | Ledger effect                                       |
| ------ | ---------- | ----------- | --------------------------------------------------- |
| Create | house      | nobody      | writes the auction, `open`                          |
| Bid    | bidder     | house       | reads the auction, writes the hash of the bid       |
| Close  | house      | nobody      | rewrites the auction, `closed`                      |
| Reveal | house      | nobody      | rewrites the auction, `ended`, with the winning bid |
| Audit  | bidder     | nobody      | none: the bidder only reads                         |

Only the bid needs two parties: the bidder's view starts it and the house's view
answers. The other steps are views that one node runs on its own. The two
states are in [`states/states.go`](states/states.go). The auction rules that
every party applies (the hash check, the choice of the winner and the audit)
are plain functions in [`views/rules.go`](views/rules.go), unit tested without
a network.

```mermaid
sequenceDiagram
    accTitle: A sealed-bid auction
    accDescr: The house creates the auction as open. A bidder builds a bid that reads the auction and carries only the bid's hash, its commitment, with the bid itself as transient data; it keeps its own bid in its local store, signs the transaction and sends it to the house, which records the bid in its local store and endorses. The bidder submits the bid. The house closes the auction, so a bid that read the open auction fails at commit, and then reveals the winner and the winning bid. The bidder audits the result against the commitments on the ledger and gets won, lost or house-misbehaved.
    participant B as Bidder
    participant H as House
    participant L as Chaguar network
    H->>L: Create: the auction, open
    Note over B: Keep its own bid in its local store
    Note over B: Sign the bid transaction
    B->>H: Bid transaction: reads the auction,<br/>writes the commitment, the bid as transient data
    Note over H: Record the bid in its local store
    H-->>B: Endorsement
    B->>L: Submit the bid
    H->>L: Close: the auction, closed
    Note over L: A bid that read the open<br/>auction fails at commit
    H->>L: Reveal: ended, the winner and the winning bid
    B->>L: Audit: read the auction and the commitments
    Note over B: won, lost or house-misbehaved
```

### Create an auction

Before the first auction, `InitView` registers the `auction` namespace with the
house's committer, so the house follows the transactions committed there. Then
`CreateAuctionView` in [`views/house.go`](views/house.go) builds a transaction
that writes an `Auction` with status `open`. The house is the only party, so it
endorses its own transaction and submits it:

```go
auction := &states.Auction{Item: c.Item, Status: states.Open}
if err := tx.AddOutput(viewCtx.Context(), auction); err != nil {
	return nil, errors.Wrap(err, "failed adding the auction")
}
if err := submit(viewCtx, tx, house); err != nil {
	return nil, errors.WithMessage(err, "failed creating the auction")
}
```

### Place a sealed bid

A bid is one transaction that the bidder builds and signs, and the house
endorses. `PlaceBidView` in [`views/bidder.go`](views/bidder.go):

1. Reads the auction as an input. The bid then depends on the auction's
   current version, so a bid that races the close fails at commit.
1. Gives the bid the transaction's ID, and reads the bid's key while it does
   not exist yet. The key, `states.BidKey`, is made from the auction's ID and
   the bid's, so it is never an auction's key. Because the transaction read the
   key as absent, the committer rejects it if anything is written under that
   key first.
1. Adds the bid with `state.WithHashHiding()`. The ledger gets the SHA-256 hash
   of the bid's JSON encoding: the bid's _commitment_, which binds the bidder
   to the bid without revealing it. The bid itself travels to the house as
   transient data, which is never ordered or stored on the ledger.
1. Keeps its own bid in its node's local store, to audit the reveal later.
1. Signs, collects the house's endorsement, and submits.

```go
bid := &states.Bid{ID: tx.ID(), AuctionID: auction.ID, Bidder: me, Price: p.Price, Nonce: nonce}
// ...
if err := readAbsent(viewCtx.Context(), tx, bidKey); err != nil {
	return nil, err
}
if err := tx.AddOutput(viewCtx.Context(), bid, state.WithHashHiding()); err != nil {
	return nil, errors.Wrap(err, "failed adding the bid")
}
```

The house answers with `BidResponderView`. It receives the transaction and runs
`validateBid`, which does what the chaincode does in Fabric. It checks that the
transaction writes only the bid and reads only the auction and the bid's absent
key, that the bidder signed, and that the price is positive. If any check
fails, the responder returns the error to the bidder and does not endorse. The
house trusts nothing in the transaction that it cannot check, because the
bidder controls all of it, the transaction's ID included:

- The auction is open according to the ledger. The house reads the auction
  from its own vault. A bidder can put a copy of a closed auction that says it
  is open into the transaction's transient data, where the state service looks
  for the preimage of a hash-hidden state; `tx.GetInputAt` returns an error
  for a copy that does not hash to the value on the ledger.
- The bid read the auction at the version the house sees open. The bidder
  records the version of each read, and the committer only checks it against
  the ledger when the bid commits. A bid that recorded the version the close
  will produce would get the house's endorsement while the auction is open and
  commit after the close.
- The bid is written under its own key, `states.BidKey` of its auction and its
  ID, and its ID is the transaction's. On Chaguar the bidder chooses the
  transaction's ID, so the key's shape is what keeps a bid off an auction, and
  the read of the absent key is what keeps it off another bid.
- The bid matches its commitment. `tx.GetOutputAt` returns an error for a bid
  in transient data that does not hash to the value written, and the house
  checks the hash again itself. Otherwise a bidder could commit the hash of one
  price and show the house another.

```go
if err := CheckBidKey(key, tx.ID(), bid); err != nil {
	return nil, err
}
if err := CheckCommitment(written, bid); err != nil {
	return nil, err
}
// ...
read, err := qe.GetState(ctx, Namespace, bid.AuctionID)
if err != nil {
	return nil, errors.Wrapf(err, "failed reading auction [%s]", bid.AuctionID)
}
if read == nil || len(read.Raw) == 0 {
	return nil, errors.Errorf("auction [%s] not found", bid.AuctionID)
}
// ...
auction := &states.Auction{}
if err := json.Unmarshal(read.Raw, auction); err != nil {
	return nil, errors.Wrapf(err, "failed decoding auction [%s]", bid.AuctionID)
}
if auction.Status != states.Open {
	return nil, errors.Errorf("auction [%s] is not open", bid.AuctionID)
}
```

The house then records the bid in its local store, under a key that includes the
bid's commitment, and endorses the transaction. Once the bidder submits it and
it commits, the ledger holds the bid's commitment in a transaction that the
house endorsed, and the bidder holds the bid that matches it. The house checks
the bidder's signature over the transaction's reads and writes, but the
namespace's policy requires only the house's, so the committed transaction need
not carry the bidder's: the bidder's proof is its bid and the commitment the
house endorsed. [`views/cheat.go`](views/cheat.go) is a cheating bidder that
sends a forged open auction after the close; the suite checks that the house
refuses it.

### Close the auction

`CloseAuctionView` rewrites the auction with status `closed`. From then on the
house refuses new bids. A bid that read the open auction before the close fails
at commit, because the auction's version changed.

### Reveal the winner

`RevealView` reads the bids the house recorded for the auction and keeps those
whose transaction committed as valid and whose commitment the ledger holds: the
record is the house's own copy, and the ledger is what every bidder audits
against. It picks the highest price; between equal prices, the smallest bid ID
wins. The choice is deterministic, so each bidder can check it against its own
bid, but not fair: a bidder chooses its bid's ID, so it can make sure it wins a
tie. The house then rewrites the auction with status `ended`, the winner, and
the winning bid's JSON encoding: exactly the bytes whose hash the ledger holds.

### Audit the result

`AuditView` runs on a bidder's node and involves nobody else. It reads the
bidder's own bid from its local store and checks that its transaction
committed. It then reads the ended auction and the commitments the ledger holds
under the winning bid's key and under its own, and calls `Audit` from
[`views/rules.go`](views/rules.go), which returns one of:

- `won`: the winning bid is the bidder's own;
- `lost`: the published bid matches its commitment and beats the bidder's;
- `house-misbehaved`: the published bid does not match its commitment, belongs
  to another auction or to someone other than the named winner, the bidder's
  own commitment is gone from the ledger, or the bidder's own bid should have
  won;
- `not-ended`: the auction has no winner yet.

## Why each bid has a nonce

A price is a small number. If the ledger held the hash of the price alone,
anyone could hash every plausible price and find the match. Each `Bid` carries
32 random bytes in `Nonce`, so its commitment reveals nothing about the price
until the house publishes the bid.

## What the house can and cannot do

The house sees every bid in clear: bidders trust it not to leak bids while the
auction is open. In exchange, the ledger limits what it can do with them:

- It cannot change a committed bid: the bid's commitment is on the ledger, and
  the audit checks the published bid against it.
- It cannot drop a committed bid: the ledger holds its commitment in a
  transaction the house endorsed, Reveal counts a recorded bid only if the
  ledger holds its commitment, and the audit checks that the commitment is
  still there.
- It cannot quietly pick a lower bid as the winner, or name someone else as
  the winner: the audit of the bidder who placed the higher bid reports
  `house-misbehaved`, and that bidder keeps its own bid as proof.

The audit does not catch everything:

- The house can refuse to endorse a bid, or never reveal the winner. A refused
  bid never reaches the ledger, so the bidder has nothing there to show.
- The house is the only endorser, so it can commit bids of its own under
  invented bidders, even after the close or in the reveal transaction itself.
  A fake higher bid audits as `lost` for everyone. A signature by the named
  bidder over the bid itself, which the audit could check, would close this
  gap; the example leaves it out.
- All bidders are in one organization, and each bid's bidder identity is on
  the ledger next to its commitment, so bidders are not anonymous.

Acting on a `house-misbehaved` result, for example with a dispute transaction,
is outside this example.

## Compared with the chaincode sample

| Concern              | `auction-simple` (chaincode)                                                                                     | This example (views)                                                                                       |
| -------------------- | ---------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| Keeping bids private | The bid goes into the implicit private data collection of the bidder's organization, passed in as transient data | The bid goes from the bidder's view to the house's view in transient data, with no collection to configure |
| Placing a bid        | Two transactions: `bid` stores the bid, `submitBid` adds its hash to the auction                                 | One transaction, signed by the bidder and endorsed by the house                                            |
| Validation           | Chaincode, packaged and deployed to the peers                                                                    | Go code in the house's responder view                                                                      |
| Endorsement          | State-based endorsement adds each bidder's organization to the auction's policy                                  | A fixed policy: the house's organization                                                                   |
| Revealing            | Each bidder reveals its own bid; the organizations endorse the end only if no unrevealed bid would win           | The house publishes the winning bid; each bidder audits it                                                 |
| Sequencing the steps | Node.js scripts and `network.sh`, run by hand in order                                                           | A Go test calls each step's view in order; within a bid, the bidder's view drives the house's view         |

Some of these differences come from FSC, and some from choices this example
makes:

- FSC removes the chaincode to package and deploy, puts the validation in a
  view as Go code, and moves the bid between two nodes in a session instead of
  through a private data collection.
- This example chooses a house that is the only endorser, sees every bid and
  reveals the winner. That is why a bid is one transaction and the policy is
  fixed, and why bidders detect cheating after the fact instead of blocking
  it.

The trust model of `auction-simple`, where no single party sees every bid and
every bidding organization has to agree to the end, can be built with FSC too:
the namespace's policy would require each bidding organization, each bidder's
node would endorse the close and the reveal after checking them against its own
bid, and bidders would reveal their own bids. This example keeps the simpler
design, because it shows a transaction that two parties build together and
validation written as a view.

## Running the example

The suite needs Docker, Go, and the Chaguar tools and images. From the
repository root, install them once, passing an absolute `FAB_BINS`:

```bash
make install-chaguar-tools pull-images-chaguar pull-images-database FAB_BINS=/absolute/path/to/fabric/bin
```

Then run the suite:

```bash
make examples-auction FAB_BINS=/absolute/path/to/fabric/bin
```

[`auction_test.go`](auction_test.go) runs the whole auction: alice, bob and
charlie bid 10, 30 and 20, a bid after the close, a forged bid and a bid that
reads the auction at a future version are refused, bob wins, and each bidder
audits the result. A run takes under a minute and ends with `Ran 1 of 1 Specs`
and `Test Suite Passed`.
[Integration tests](../../docs/dev/integration-tests/README.md) describes the
harness and how to run a single target.

The test calls each view through the node's view service, the way an
application does: see the [view service](../../docs/platform/view/services/view-service.md)
for calling views over gRPC or HTTP, and the
[node CLI reference](../../docs/reference/node-cli.md) for building a node
application that registers its views. The example runs on Chaguar only. Its
views use the state service, which FSC also offers on Fabric; running them on
Fabric needs a Fabric topology and is not covered here.
