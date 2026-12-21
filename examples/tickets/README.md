# Ticket booking on Chaguar

This example is for developers who run an existing system, such as a web shop
or a back office, and want to connect it to a ledger that several organizations
share. It sells concert tickets. A promoter creates events, and two resellers
in different regions sell seats of the same events to their own customers.
Each organization runs one FSC node. Each node serves a small JSON REST API,
and does the multi-party work and the ledger work behind it. The existing
system only makes HTTP calls.

When both resellers sell the same seat at the same moment, the shared ledger
commits one sale and the other gets `409 lost_race`. The example shows that
happen, and explains what the ledger gives each organization and what it does
not.

## Try it

You need Go, Docker, the developer tools (`make install-tools`), and the
Chaguar tools and images with `FAB_BINS` set. The
[Development guide](../../docs/dev/development.md) has each step:
[Chaguar](../../docs/dev/development.md#chaguar) and
[Set `FAB_BINS`](../../docs/dev/development.md#set-fab_bins). From a clone of
the repository:

```bash
make install-tools install-chaguar-tools pull-images-chaguar
export FAB_BINS=/path/to/fabric/bin
make run-examples-tickets
```

The first run builds the node binaries and pulls the Chaguar images. When the
network is up, the command prints a URL and a `curl` command for each of the
three nodes. Open the three URLs in three browser windows: the browser warns
about the certificate, which comes from the CA the test network generates.

1. On the promoter's page, create an event or use one of the two sample events.
1. In both reseller windows, pick the same event and tick "Hold 5 s before
   submitting".
1. Click the same free seat in both windows within 5 seconds. One window shows
   the ticket reference; the other says it lost the race.

Ctrl-C stops the network.

## The parties

| FSC node      | Organization | Role                                              |
| ------------- | ------------ | ------------------------------------------------- |
| `promoter`    | `Promoter`   | creates and edits events; endorses every sale     |
| `reseller-eu` | `ResellerEU` | sells seats; its customers stay in its own system |
| `reseller-us` | `ResellerUS` | sells seats; its customers stay in its own system |

Customers have no node and no ledger identity. Payment and customer accounts
stay in the reseller's existing system. A sale returns a random ticket
reference, and the reseller's system keeps which customer holds it. The ledger
never sees a name or an email address: every organization reads it, and it
keeps every sale forever, which makes it the wrong place for personal data.

## Words used here

Chaguar is the ledger
([Chaguar platform](../../docs/platform/chaguar/README.md)). Its state is a
set of keys and values, grouped into namespaces. Here everything lives in the
`tickets` namespace. A transaction lists the keys it read, with the version it
saw, and the keys it writes. The ledger commits a transaction only if every key
it read is still at that version.

An endorsement is an organization's signature on a transaction, saying it
checked it. A namespace's endorsement policy says whose endorsements a
transaction needs. Here it is any member of the Promoter organization
(`AND('PromoterMSP.member')` in [`topology.go`](topology.go)). Chaguar runs no
chaincode, so the promoter's check before it endorses is the only place where
the rules of a sale run. Those rules are plain Go in
[`views/rules.go`](views/rules.go), with unit tests next to them.

A view is the Go code an FSC node runs for one step of a protocol. A responder
is the view that answers another node over an FSC session. The
[Programming model guide](../../docs/platform/view/programming-model.md)
explains both.

## Why a shared ledger here

Each reseller reads every sale straight from the ledger, not from the
promoter's database. It can check on its own which seats are sold and by whom.
The promoter can't later deny a sale it endorsed, and can't change the history
unnoticed: every change is a new transaction carrying its signature, on a
ledger all three organizations read. Neither reseller hosts the other's system
of record, and neither depends on the other being up.

What the ledger does not protect against here is the promoter. It is the only
endorser, so it decides every sale, and nothing stops it from endorsing a
transaction that breaks its own rules. If the promoter is down, nobody can
sell. That is the trust model of a ticketing business where the promoter owns
the inventory. If the resellers must not have to trust the promoter, the
namespace's policy can require the selling reseller's endorsement as well, so
that no sale commits without both signatures.

## What is on the ledger

| Key             | Written by | Holds                                                    |
| --------------- | ---------- | -------------------------------------------------------- |
| `events`        | promoter   | the list of event IDs                                    |
| `event/<id>`    | promoter   | name, artist, venue, date, number of seats, price        |
| `seat/<id>/<n>` | a reseller | the reseller that sold seat `n`, price, ticket reference |

A seat key is written once, when the seat is sold, and never changes.

Chaguar's query service reads a list of keys you name and has no range queries.
So every key here can be computed. The event list is a single key. An event's
seats are numbered `1` to `seats`, and the availability of every listed event
is one batched read of their seat keys ([`views/ledger.go`](views/ledger.go)).
An event has at most 200 seats (`MaxSeats` in
[`states/states.go`](states/states.go)) to keep that read small; a real venue
would split its seats into blocks under separate keys. Every node reads the
ledger directly: a reseller never asks the promoter which events exist. Only
the promoter writes `events`, and it creates one event at a time, so two
creates never conflict on the key.

## Selling a seat

[`views/reseller.go`](views/reseller.go) and
[`views/promoter.go`](views/promoter.go) hold the two sides:

1. The reseller's API receives `POST /api/events/{id}/seats/{n}`.
1. `BuyView` builds a transaction. It reads `event/<id>`, so the sale is tied
   to the price it charges, and reads `seat/<id>/<n>`, which must not exist
   yet. Then it writes the seat.
1. It sends the transaction to the promoter over an FSC session.
   `SaleResponderView` reads the event and the seat from the ledger itself,
   never from the transaction. It checks the rules, including that the
   transaction read the missing seat key: without that read, the ledger would
   accept the write as an overwrite of a seat someone else sold. Then it
   endorses.
1. The reseller submits the transaction and waits until it is committed.

The promoter keeps no seat locks. If two resellers ask for the same seat at
the same time, it endorses both. Both transactions read the seat while it did
not exist. The ledger commits the first and rejects the second, because its
read is out of date.

```mermaid
sequenceDiagram
    accTitle: Two resellers racing for one seat
    accDescr: Reseller A and reseller B each build a sale of the same seat, which reads the seat key while it does not exist. The promoter keeps no seat locks and endorses both, after reading the event and the seat from the ledger itself. A submits first and its sale commits. B's sale is rejected at commit because its read of the seat is out of date; B asks the ledger for the status, finds the seat held by A, and answers 409 lost_race.
    participant A as Reseller A
    participant B as Reseller B
    participant P as Promoter
    participant L as Chaguar network
    A->>P: Sale of seat 12, reads the missing seat key
    P-->>A: Endorsement, after its own ledger reads
    B->>P: Sale of seat 12, reads the missing seat key
    P-->>B: Endorsement: no seat locks
    A->>L: Submit
    L-->>A: Committed
    B->>L: Submit
    L-->>B: Rejected: the seat read is out of date
    Note over B: Status and seat lookup:<br/>409 lost_race
```

If waiting for the commit fails, the reseller asks the ledger for the
transaction's status. A sale that committed anyway succeeds. A rejected sale
is `409 lost_race` when another reseller now holds the seat, and
`409 conflict` otherwise, for example when the promoter changed the price while
the sale waited. A sale the ledger hasn't decided yet is `504 pending`: its
message holds the ticket reference, so the reseller's system can look the seat
up before selling it again. The promoter's own creates and edits are resolved
the same way, so an edit that lost to another edit is `409 conflict`, and a
create whose outcome isn't known yet is `504 pending` with the event's ID.

## Two layers stop a double sale

| Layer                                                   | Error code     |
| ------------------------------------------------------- | -------------- |
| the reseller or the promoter sees that the seat is sold | `already_sold` |
| the ledger rejects the second sale at commit            | `lost_race`    |

When two people click in two browsers, the first sale has usually committed
before the second request even reaches the promoter, so the first layer catches
it. To show the second layer, a buy in demo mode takes a `hold`: a pause
between the promoter's endorsement and the submission, as a Go duration such as
`?hold=5s`, at most `10s`. The web page's "Hold 5 s" checkbox sets it. The
integration suite uses it to test the commit path.

## The REST API

The handlers are in [`api/api.go`](api/api.go). Each one decodes the request,
runs a view in the same process through the node's view manager, and encodes
the result:

```go
func (h *handlers) buy(w http.ResponseWriter, r *http.Request) {
	in, err := h.parseBuy(r.PathValue("id"), r.PathValue("n"), r.URL.Query().Get("hold"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	out, err := h.mgr.InitiateView(r.Context(), &views.BuyView{Buy: in})
	reply(w, http.StatusCreated, out, err)
}
```

The example's SDK ([`sdk.go`](sdk.go)) mounts them on the node's web listener,
`fsc.web`, with `WebServer.RegisterHandler`. The node's health and metrics
endpoints are mounted the same way.

| Route                             | Node      | Result                    |
| --------------------------------- | --------- | ------------------------- |
| `GET /api/events`                 | all       | events with sold counts   |
| `GET /api/events/{id}`            | all       | one event with every seat |
| `POST /api/events`                | promoter  | `201` and the new event   |
| `PUT /api/events/{id}`            | promoter  | the updated event         |
| `POST /api/events/{id}/seats/{n}` | resellers | `201` and the sold seat   |

`date` is `YYYY-MM-DD`, `price` is in the currency's smallest unit, and `seats`
is 1 to 200. A `PUT` changes the name, artist, venue, date and price; the
number of seats is fixed when the event is created, and a `PUT` that changes it
gets `400`. With the paths that `make run-examples-tickets` prints:

```bash
curl --cacert ca.crt --cert tickets-client.crt --key tickets-client.key \
  -X POST https://localhost:<promoter port>/api/events \
  -d '{"name":"Neon Nights","artist":"Neon","venue":"Berlin","date":"2027-03-02","seats":40,"price":50}'
```

```json
{"id":"05506028c8fe4b8d","name":"Neon Nights","artist":"Neon","venue":"Berlin","date":"2027-03-02","seats":40,"price":50}
```

A reseller then sells seat 7, with the reseller's own client certificate:

```bash
curl --cacert ca.crt --cert tickets-client.crt --key tickets-client.key \
  -X POST https://localhost:<reseller port>/api/events/05506028c8fe4b8d/seats/7
```

```json
{"event":"05506028c8fe4b8d","seat":7,"reseller":"reseller-eu","price":50,"ticket":"c41f9cde294b3776c37d0582eacd3f16"}
```

What goes wrong in a view becomes an HTTP status your system already handles,
in one function ([`api/errors.go`](api/errors.go)). Error bodies are
`{"error": "<code>", "message": "<text>"}`, except the `401`, which the node's
web listener sends before the handlers run. An unexpected error gets a generic
message, and its details go to the node's log.

| What happened                                  | Status | Code           |
| ---------------------------------------------- | ------ | -------------- |
| bad input                                      | 400    | `bad_request`  |
| no client certificate                          | 401    |                |
| client certificate not trusted by this node    | 403    | `forbidden`    |
| unknown event, or no such seat                 | 404    | `not_found`    |
| seat already sold                              | 409    | `already_sold` |
| lost the race at commit                        | 409    | `lost_race`    |
| the event changed while the request waited     | 409    | `conflict`     |
| the promoter refused the sale for another rule | 422    | `refused`      |
| the promoter could not be reached              | 503    | `unavailable`  |
| submitted, but the outcome is not known yet    | 504    | `pending`      |

### Who may call the API

Every `/api` route is registered with `RequireClientCert`, so a request needs a
client certificate from a CA the listener trusts; without one it gets `401`. In
this example's network every FSC node gets its TLS certificate from one shared
CA, so that check alone would let `reseller-us` buy through `reseller-eu`'s API.
The handlers therefore also accept only the client certificates of the node's
own organization's systems, listed in the PEM file that `tickets.api.clients`
names ([`api/auth.go`](api/auth.go)). Any other certificate gets `403`, even
the node's own TLS certificate, so the existing system never needs the node's
key. The integration suite issues each organization's system a client
certificate of its own.

### Why not the generic view API

Every FSC node can also serve its views over HTTP, at
`/v1/ViewService/ProcessCommand`. That API needs no handler code, but each
request is a signed protobuf command carrying the caller's FSC identity. That
suits FSC clients, but an existing web shop can't call it with `curl`, so this
example serves its own routes.

## The web page

In demo mode, each node also serves a page at `/`: the promoter's has the event
form and the sold counts, and a reseller's has the seat grid. The pages are Go
`html/template`, styled with [Beer CSS][beercss] (Material Design 3), and call
the same views as the API ([`api/ui.go`](api/ui.go)). The stylesheet is
embedded in the binary, so the page works offline. The pages use no icon
classes, because the icon fonts are not vendored
([`api/static/README.md`](api/static/README.md)). After a buy, the page shows
the same call through the REST API and its response.

The page has no login: anyone who can reach the port can create events or buy
seats through it, without the API's certificate check. Its forms accept posts
only from the page itself (Go's `http.CrossOriginProtection`), so another web
site you visit can't submit them. Never expose it outside your machine.

[beercss]: https://www.beercss.com

## From this example to production

The integration test harness, `nwo`, runs the Chaguar ledger and the three FSC
nodes on your machine. In a real deployment the organizations agree on who
runs the Chaguar ordering service and committer, and each organization runs
its own FSC node, with its own keys and database, next to its existing system.
[Node configuration](../../docs/configuration.md) and the
[Chaguar platform](../../docs/platform/chaguar/README.md) describe what a
node needs.

The example reads these settings from each node's `core.yaml`. `CORE_`
environment variables override them, as in `CORE_TICKETS_DEMO=true`.

| Key                   | Meaning                                                    |
| --------------------- | ---------------------------------------------------------- |
| `tickets.api.clients` | PEM file of the client certificates `/api` accepts         |
| `tickets.promoter`    | the promoter's node name (`fsc.id`); default `promoter`    |
| `tickets.demo`        | `true` serves the web page and accepts `hold`; default off |

Without `tickets.api.clients`, `/api` answers `403` to every caller. A seat
records the selling reseller's `fsc.id`, and the promoter compares it with the
name its endpoint resolver gives the caller, so the two must match.
`fsc.web.enabled` must be `true`, or the API has nowhere to mount. Keep
`tickets.demo` off: it serves the unauthenticated page and lets a caller hold
an endorsed sale.

## Limitations

- The promoter decides every sale and is a single point of failure; see
  [Why a shared ledger here](#why-a-shared-ledger-here).
- A price change that commits before the promoter checks a sale gives
  `422 refused`, not `409 conflict`.
- The trusted client certificates are read once, when the node starts.
- Any FSC node the promoter can resolve may sell seats; there is no list of
  allowed resellers.
- Out of scope: cancelling events, returns, payment, and seat quotas per
  reseller.

## Running the suite

The integration suite starts Chaguar and the three nodes, drives the REST API,
and loads each node's page:

```bash
make examples-tickets
```
