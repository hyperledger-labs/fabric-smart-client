# Trading on Chaguar

This example is a small economy of four producers who trade goods through a
market. A mine produces gold and a forest produces wood. A refinery turns gold
into bars and a mill turns wood into planks. Each producer is an FSC node, and
so is the market. The goods and coins are recorded on a Chaguar ledger.
Chaguar is a ledger built from Hyperledger Fabric with its
own transaction processing; FSC runs on it through the
[Chaguar platform](../../docs/platform/chaguar/README.md).

The example is about how nodes work with each other. A buyer finds a listing on
the market's notice board, contacts the seller's node directly, and the two
haggle over the price. Nobody else sees the haggling. When they agree, they
sign one transaction that moves the goods one way and the coins the other.
Either all of it commits or none of it does.

For the programming model itself, read the
[Programming model guide][programming-model] first. To run the example right
away, see [Running the example](#running-the-example).

[programming-model]: ../../docs/platform/view/programming-model.md

## The parties

| FSC node   | Organization | Role                                                              |
| ---------- | ------------ | ----------------------------------------------------------------- |
| `market`   | `Org1`       | runs the notice board; validates and endorses every transaction   |
| `mine`     | `Org2`       | produces gold                                                     |
| `forest`   | `Org2`       | produces wood                                                     |
| `refinery` | `Org2`       | refines gold into bars, at 2 units of gold per bar                |
| `mill`     | `Org2`       | mills wood into planks, at 2 units of wood per plank              |

The network has one namespace, `trading`. Its endorsement policy requires
`Org1`, so the market's FSC node is the only endorser. It does the job that
chaincode does in Fabric, and its checks are plain Go functions in
[`views/rules.go`](views/rules.go). [`topology.go`](topology.go) defines the
network and registers each node's views. Every producer runs the same views.
What each one may produce or refine is decided by the market's registry.

## What is on the ledger

[`states/states.go`](states/states.go) defines four states, all stored in
clear:

- a lot is a quantity of one kind of goods with one owner, such as
  10 gold owned by the mine. A lot is always sold whole, and counts how often
  it was sold;
- a balance holds one producer's coins;
- a listing offers a lot for sale at an asking price. It is `open` until
  the lot is sold, and then records the agreed price. It also records how
  often the lot had been sold when it was listed;
- the registry gives each producer its role. The market writes it once, at
  setup.

## Who can see what

Everything on the ledger is in clear, so every organization in the network can
read every lot, every balance and every agreed price. Trading partners and
competitors alike can see who owns what and what it sold for. What stays
private is the negotiation: the offers and counters travel only between the
buyer's and the seller's nodes, and the seller's floor and the buyer's budget
never leave their own node. The market also sees every browse request. Hiding
holdings and prices too takes a privacy-preserving token layer, such as
[Panurus](https://github.com/LFDT-Panurus/panurus), which is built on FSC.

## Setting up

The market's `SetupView` writes the registry and a balance of 1000 coins for
each producer in one transaction. The market is the only party, so it builds
the transaction, endorses it itself, and submits it. Setup runs once. A second
call fails.

## Producing, refining, listing

These three steps involve one producer and the market. The producer builds the
transaction and signs it, and the market's `MarketView` checks it and endorses
it.

- `ProduceView` creates a lot of raw goods. The market checks
  that the registry lets this producer make this kind. The forest cannot mine
  gold.
- `RefineView` deletes a raw lot and creates the refined lot in
  the same transaction, so the same gold can't be refined twice. The market
  checks the rate: 10 gold make exactly 5 bars, owned by the refiner.
- `ListView` creates an `open` listing for a lot the seller owns.
  Only the asking price goes on the ledger. The seller also picks a floor (the
  lowest price it will accept) and a step (how far it comes down per round).
  Those stay in the seller node's local store and never leave it.

The market reads every state it checks from the ledger, never from the
producer's description of it.

## Trading

A trade is `BuyView` on the buyer's node. It runs `BrowseView`, which
`BoardView` answers on the market, negotiates with `SellerView` on the seller's
node, and has `MarketView` endorse the swap. In
[`views/trade.go`](views/trade.go) it reads top to bottom in three steps.

### 1. Browse

The buyer asks the market for open listings of a kind and quantity, say
6 gold. Chaguar's query service reads one key at a time and cannot scan the
ledger for listings. The market endorses every listing, though, so when it
endorses one it pins the listing's ID on its notice board, a list in its local
store. Before it answers, it reads every pinned listing back from the ledger
and keeps only the ones that are still `open` and whose lot the seller still
owns and has not sold since, so the board is only an index into the ledger. A
seller can list a lot twice, and once the lot is sold through one listing, the
other one drops off the board for good, even if the lot is later sold back.
[Listing states](../../docs/platform/chaguar/README.md#listing-states) in the
Chaguar platform documentation describes this pattern and its alternative.

### 2. Negotiate

The buyer opens a session with the seller named on the listing and sends an
offer. From here on the two nodes talk directly, and nothing they say reaches
the ledger or the market. In chaincode, the offers would be state on the
ledger; here they are a conversation between two nodes, and the protocol is
code in the two views.

Each side decides with a `Negotiator`
([`views/negotiate.go`](views/negotiate.go)), and both follow the same rule.
Each side accepts a price at least as good as its own. Otherwise it concedes
one step toward its limit, accepts if the other side's price is now good
enough, and counters with its new price if not. After three counters it gives
up. The buyer starts at its opening price, the seller at its asking price.
Their limits are the buyer's budget and the seller's floor, and neither side
ever learns the other's limit. A seller cannot list below its own floor, and a
buyer cannot open above its budget or bid more than it holds.

The first trade in the test goes like this, from the browse to the swap
described below. The mine asks 100 with a floor of 90 and a step of 5. The
refinery opens at 80 with a budget of 100 and a step of 10:

```mermaid
sequenceDiagram
    accTitle: A trade, from browsing to the swap
    accDescr: The refinery, the buyer, asks the market for open listings and gets the ones still open on the ledger. It opens a session with the mine, the seller, and offers 80; the mine counters 95, the refinery counters 90, and the mine accepts 90. The refinery builds the swap and signs it, then sends it to the mine over the same session; the mine checks the agreed price and signs. The market endorses the swap after its own checks, and the refinery has it ordered and waits for finality.
    participant B as Refinery (buyer)
    participant S as Mine (seller)
    participant M as Market
    participant N as Chaguar network
    B->>M: Browse: open listings
    M-->>B: Listings still open on the ledger
    B->>S: offer 80
    S-->>B: counter 95
    B->>S: counter 90
    S-->>B: accept 90
    Note over B: Build the swap and sign it
    B->>S: Swap transaction, over the same session
    S-->>B: Signature, after checking the agreed deal
    B->>M: Swap transaction
    M-->>B: Endorsement, after the market's checks
    B->>N: Order it, wait for finality
```

### 3. Swap

On a deal, the buyer builds one transaction with the command `swap`. It reads
the listing, the lot and both balances, and writes all four back: the listing
`sold` at 90, the lot owned by the refinery, 90 coins less for the refinery
and 90 more for the mine.

The buyer signs first. The transaction then goes to the seller over the same
session as the negotiation. The seller checks that the transaction sells this
listing at the agreed price and pays the seller, then signs. Last, the market
endorses it, after checking that:

- the transaction touches exactly these four keys;
- the listing was `open` and is the seller's offer of this lot, made since the
  lot was last sold;
- the buyer can pay;
- only the listing's status and price, the lot's owner and trade count, and
  the two balances change, the balances by exactly the price;
- buyer and seller both signed.

## Two buyers, one listing

While a seller is negotiating a listing, it holds that listing. Any other
buyer who asks about it is turned away as `busy`, and once the first deal is
final the listing is no longer `open` anyway. An honest seller never agrees to
two deals on the same listing.

A lot listed twice can still reach two deals, one per listing, and a dishonest
seller could sign two swaps for one lot. The ledger stops both. The market
refuses a swap on a listing that is already `sold`, or whose lot was sold since
it was listed. If two swaps arrive at the same time, both read the same version
of the lot, so the one ordered second fails its version check at commit. The
test shows the hold; it does not stage a dishonest seller.

The hold lives in the seller node's memory. A restart drops it, which costs
nothing, because the ledger check still applies. The hold gives buyers no
fairness: one buyer can keep a listing busy for as long as its negotiation
lasts.

## What the market can and cannot do

The market endorses every transaction, so it has to be trusted to apply the
rules. It also sees every transaction and every browse request. It does not
see the negotiation: the offers, the counters, the buyer's budget or the
seller's floor.

The endorsement policy asks for `Org1` only, so nothing on the ledger stops the
market from writing a state on its own, for example handing itself a lot.
Producers rely on the market to apply the rules, as Fabric users rely on the
peers that run their chaincode. What the producers' signatures give them is a
record of what each of them agreed to. Compared with a database run by the
market, the ledger adds a shared, tamper-evident history that every
organization holds and that carries the signatures of both sides of every
trade.

## Taking this further

The example keeps a few things simple that a real deployment would not:

- The seller's hold and the market's notice board live in a node's local memory
  or store. They are conveniences on top of the ledger, which decides every
  trade.
- Coins are a number in a state that the market creates at setup.
- All four producers belong to one organization, `Org2`. With one organization
  per company, each producer's node gets its own organization's identity in
  [`topology.go`](topology.go); the views stay the same.
- The market alone endorses. An endorsement policy that also requires the
  buyer's and the seller's organizations would stop the market from writing
  states on its own, at the cost of every producer's organization running an
  endorser.

To add a kind of goods, add it to [`states/states.go`](states/states.go) with a
role that produces or refines it, and extend `Produces`, `RefinedKind` and
`Refines` in [`views/rules.go`](views/rules.go). A new transaction is a view on
the producer and one `RegisterResponder` line for `MarketView` in
[`topology.go`](topology.go), plus its rule.

## Running the example

The suite needs Docker, Go, and the Chaguar tools and images. From the
repository root, install them once, passing an absolute `FAB_BINS`:

```bash
make install-chaguar-tools pull-images-chaguar pull-images-database FAB_BINS=/absolute/path/to/fabric/bin
```

Then run the suite:

```bash
make examples-trading FAB_BINS=/absolute/path/to/fabric/bin
```

A run takes about a minute and a half and ends with `Ran 1 of 1 Specs` and
`Test Suite Passed`.
[Integration tests](../../docs/dev/integration-tests/README.md) describes the
harness.

[`trading_test.go`](trading_test.go) runs the whole economy:

1. The market sets up the four producers with 1000 coins each.
2. The mine sells 10 gold to the refinery for 90.
3. The refinery makes 5 bars and sells them to the mill for 180.
4. The forest sells 20 wood to the mill for 50.
5. The mill makes 10 planks and sells them to the refinery for 130.
6. A negotiation for another 4 gold ends without a deal, twice. The listing
   stays open, and nothing moves.
7. The refinery and the mill try to buy the same 6 gold at the same time.
   Exactly one of them gets it.
8. The mill lists its bars twice and the refinery buys them. The other listing
   drops off the board, and stays off when the refinery sells the bars back.

Before the last step, the test checks that the balances still add up to 4000
coins and that every lot has the owner the trades say it should. The rule
checks and the negotiation rule have their own unit tests in
[`views/`](views/).
