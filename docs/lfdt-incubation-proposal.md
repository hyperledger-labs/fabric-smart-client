# Fabric Smart Client incubation proposal

This page is the draft of the Fabric Smart Client (FSC) proposal to enter the
_Incubation_ state of LF Decentralized Trust (LFDT). It follows the [proposal
template][template] of the LFDT Technical Advisory Council (TAC). [Open
items](#open-items) lists what is still missing before it is submitted.

[template]: https://github.com/LF-Decentralized-Trust/project-proposals/blob/main/proposals/0000-template.md

## Sponsors

- Marcus Brandenburger <bur@zurich.ibm.com>
- Angelo De Caro <adc@zurich.ibm.com>
- Evan Yan <evanyan@sign.global>

## Abstract

FSC is a Go framework for building multi-party applications on distributed
ledgers. Developers write a business process as a set of views, one per party,
that exchange messages over peer-to-peer sessions. FSC handles identities,
transaction endorsement, ordering, commit tracking and storage. It supports
Hyperledger Fabric and Chaguar.

## Context

FSC has been a Hyperledger Lab since May 2021
([hyperledger-labs/fabric-smart-client](https://github.com/hyperledger-labs/fabric-smart-client)).
It lets developers model a business process as an interactive protocol between
parties, without writing the plumbing that ledger applications usually need:
proposal assembly, endorsement collection, commit tracking, and off-chain
channels between organizations.

Two LFDT projects build on FSC:

- [Panurus](https://github.com/LFDT-Panurus/panurus) is a token layer, brought
  to LFDT by the [Token SDK proposal][token-sdk-proposal]. [Deployments through
  Panurus](#deployments-through-panurus) describes what it uses from FSC.
- [Chaguar](https://github.com/Chaguar/chaguar) is an LFDT ledger. FSC has a
  dedicated Chaguar platform that submits transactions to the [Chaguar
  committer](https://github.com/Chaguar/committer), and the Chaguar endorser,
  which takes the place of chaincode, is built on FSC.

The [Chaguar proposal][chaguar-proposal] and the Token SDK proposal both list
FSC as a dependency, so two incubated LFDT projects rely on a framework that is
a Lab.

[token-sdk-proposal]: https://lf-decentralized-trust.github.io/project-proposals/proposals/incubation/hyperledger-token-sdk.html
[chaguar-proposal]: https://lf-decentralized-trust.github.io/project-proposals/proposals/incubation/chaguar.html

## Dependent projects

FSC depends on [Hyperledger Fabric](https://github.com/hyperledger/fabric)
(fabric-protos, the Membership Service Provider (MSP), and the peer and orderer
gRPC APIs) and on Chaguar (the `github.com/Chaguar/common` module and the
committer APIs). This proposal does not change either project. FSC's code uses
the name `fabricx` for Chaguar, for example in `platform/fabricx`.

These projects depend on FSC, and their maintainers are asked to sign off on
this proposal:

- [Panurus](https://github.com/LFDT-Panurus/panurus) imports FSC's root module
  and its `integration` module, and pins a released version. Angelo De Caro
  maintains both Panurus and FSC.
- [Chaguar](https://github.com/Chaguar/chaguar) builds its endorser on FSC.

## Motivation

Most of the code in a multi-party ledger application is not business logic. Each
party has to build transactions, collect signatures from the others, track
whether a transaction committed, keep a local copy of the relevant state, and
talk to the other parties off-chain, all while keeping identities and keys
separate. Each team writes this code again for each ledger.

FSC moves that work into a framework. A business process becomes a set of views:
the initiator runs one view, and each responder runs a matching view, connected
through a session. The ledger-specific steps (endorsement on Fabric, submission
to the Chaguar committer) sit behind a platform interface, so the same
programming model works on more than one ledger.

FSC fits inside neither Panurus nor Chaguar. Panurus is FSC's largest user, but
its scope is tokens: issuing, transferring, auditing, and privacy-preserving
token models. A general framework for multi-party applications falls outside
that scope. Chaguar is a ledger, while FSC is designed to serve several: it
supports Fabric and Chaguar, and its extension points let an application connect
to other ledgers, such as an Ethereum Virtual Machine (EVM) network (see [Other
ledgers](#other-ledgers)).

Moving FSC into incubation would:

- Put FSC under the same lifecycle, security and annual-review requirements as
  the two LFDT projects that depend on it.
- Give FSC more visibility. While FSC is a Lab, organizations find it harder to
  judge whether it is safe to build on, and new partners find it harder to join.
- Support the work underway to grow the maintainer group beyond its founding
  organization (see [Maintainer community](#maintainer-community)).

## Status

FSC is a Hyperledger Lab and requests to enter the _Incubation_ state.

### Project statistics

Figures as of 2026-12-02, over the last 12 months unless noted.

| Metric | Value |
| --- | --- |
| First commit | 2021-05-28 |
| Merged pull requests | 862 |
| Commits on `main` | 873 |
| Releases | 33 |
| Tags since 2021, across all released modules | 111 |
| Latest release | [v0.30.0](https://github.com/hyperledger-labs/fabric-smart-client/releases/tag/v0.30.0) (2026-11-30) |
| Stars / forks | 77 / 89 |
| License | Apache-2.0 |

Since September 2026 FSC has released a minor version about once a week (v0.23.0
to v0.30.0), plus patch releases from release branches.

### Contributors

24 people authored merged pull requests in the last 12 months, and 52 people
have contributed commits since the project started. By organization, as stated
on the authors' GitHub profiles (Sign from the sponsor list):

| Organization | Authors | Merged pull requests |
| --- | --- | --- |
| IBM | 4 | 640 |
| tripotreat | 1 | 25 |
| Sign | 1 | 10 |
| Supra | 1 | 8 |
| Jay Enterprises | 1 | 1 |
| No organization stated | 16 | 135 |

The three maintainers review almost every pull request.

### Security and quality signals

| Signal | Value |
| --- | --- |
| [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/hyperledger-labs/fabric-smart-client) | 9.3 / 10 (2026-11-23) |
| [OpenSSF Best Practices](https://www.bestpractices.dev/projects/4960) | Silver |
| Static analysis | CodeQL, golangci-lint and govulncheck on every pull request |
| Fuzzing | Fuzz targets run nightly |
| API compatibility | apidiff on every pull request to a release branch |
| Commit hygiene | Developer Certificate of Origin (DCO) sign-off enforced, Conventional Commits pull request titles |

## Solution

### Programming model

An FSC application runs on an FSC node. A node hosts views: Go types that
implement one party's side of a business process. An initiator view opens a
session to another node, and that node runs the responder view registered for
the initiator. The two exchange messages over the session until the protocol
completes. Views can call other views, so a complex process is made of smaller,
reusable steps. The [programming model
guide](platform/view/programming-model.md) describes it in full.

### Architecture

FSC is organized as platforms composed through dependency injection (`dig`):

- The view platform (`platform/view`): views and sessions, peer-to-peer
  communication (a WebSocket host and an optional libp2p host), endpoint
  resolution, identity and signing, storage, events, metrics (Prometheus) and
  tracing (OpenTelemetry). It does not depend on any ledger.
- The Fabric platform (`platform/fabric`): channels, chaincode invocation,
  transaction assembly, endorsement collection, ordering, delivery, finality, a
  local vault for read-write sets, and MSPs for X.509 and Idemix (anonymous
  credential) identities, including keys held in a hardware security module
  (HSM).
- The Chaguar platform (`platform/fabricx`): transaction submission to the
  Chaguar committer, finality, and the pieces the Chaguar endorser builds on.

One node can connect to several networks at once, each configured in
`core.yaml`. Applications choose which SDKs a node installs, so a node that only
needs the view platform does not pull in ledger code.

### Transactions, identity and confidentiality

FSC uses each ledger's own transaction model. On Fabric, a view assembles a
transaction, collects endorsements from the parties named in the endorsement
policy, submits it to the ordering service and waits for finality, the point at
which the transaction is committed. On Chaguar, endorsements come from FSC
endorser nodes and the transaction goes to the committer. Data shared between
parties goes over sessions, not the ledger, so parties outside the process do
not see it. Each node keeps its own identities and keys.

### Storage

Persistent state (vault, endorsement transactions, identities, bindings, audit
and key-value data) sits behind a storage driver. The supported drivers are
in-memory, SQLite and PostgreSQL. Schema migrations are versioned, and the
[rolling upgrade guide](upgrade/rolling-upgrade.md) covers upgrading a
replicated deployment node by node.

### Other ledgers

An application connects FSC to another ledger through FSC's extension points: an
SDK that the application installs registers its own services on the node, and
views use them next to FSC's sessions, identities and storage. The view platform
needs nothing ledger-specific.

The [EVM IOU example](../examples/evmiou/README.md) shows this with Hyperledger
Besu, an Ethereum client. The borrower, lender and approver nodes negotiate over
FSC sessions as in FSC's Fabric IOU (I owe you) suite, and a Solidity contract
on Besu checks their EIP-712 typed-data signatures and applies the result. All
of its EVM code lives in the example; nothing under `platform/` knows it exists.
CI runs it against a Besu development node. Panurus' EVM network support builds
on the same extension points. The Panurus maintainers agree with this scope: FSC
provides the extension points, and EVM network integration lives with the
project that needs it.

### Backward compatibility

FSC follows semantic versioning. Before 1.0, a minor release can break the API
and storage formats. Breaking changes are marked with `!` in the pull request
title and are listed in the release notes and in a per-release upgrade guide
under `docs/upgrade/` (see the [documentation index](README.md#upgrading)).

The support policy is in [Releasing](dev/releasing.md):

- The latest two minors are supported and receive backports, security fixes
  included.
- A patch release carries fixes and dependency updates only: no feature,
  breaking change, schema step or wire format change. apidiff refuses a patch
  whose Go API is incompatible.
- A node works with nodes of its own release and of the release before it, over
  peer-to-peer sessions, the view API and a shared database, so organizations
  upgrade on their own schedule (see [Rolling
  upgrades](upgrade/rolling-upgrade.md)).

Before 1.0, FSC releases a minor about once a week. From 1.0 on, minors are
released regularly, at least once a quarter, depending on the pace of
development.

Moving the repository to an LFDT GitHub organization changes the Go module path,
so the move is coordinated with the Panurus and Chaguar maintainers and ships
with an upgrade guide entry.

### Licensing and trademarks

All code is licensed under Apache-2.0. Every Go and `.proto` file carries an
SPDX license header, generated files included, and `make checks` and CI fail on
a file without one. Every commit has a DCO sign-off. Dependencies are Apache-2.0
compatible and are tracked by Dependabot and govulncheck.

The name "Fabric Smart Client" is not trademarked by any contributing company.
Because the project supports more than Fabric, the maintainers are open to a new
name and follow the LFDT marketing committee's process.

### Out of scope

- Ledgers themselves: consensus, ordering, validation and committing stay in
  Fabric, Chaguar and the other ledgers.
- Token logic, which belongs to Panurus.
- Smart contracts and chaincode.
- Built-in support for every ledger: FSC provides the extension points, and an
  integration such as EVM support lives with the project that needs it.
- Network throughput and block formation, which belong to the ledger: FSC is a
  client and endorser framework.

## Adoption

### Digital Som

Sign, the company delivering the Digital Som for the National Bank of the Kyrgyz
Republic, describes the deployment. In the quote, Fabric-X refers to Chaguar:

> Sign is delivering the Digital Som, the national digital currency of the
> Kyrgyz Republic, for the National Bank of the Kyrgyz Republic. Now in its
> pilot stage, it lets the central bank issue digital currency and commercial
> banks offer it to their customers for everyday payments. The system is built
> on Fabric-X, with Panurus as its token layer and the Fabric Smart Client (FSC)
> running the nodes at the central bank and each commercial bank. With Panurus,
> payment amounts and identities stay confidential, while the central bank keeps
> full oversight.

The National Bank of the Kyrgyz Republic describes the Digital Som project, its
stages from 2025 to 2030 and the testing of its prototype platform on
[its website][nbkr-digital-som].

[nbkr-digital-som]: https://www.nbkr.kg/index1.jsp?item=3326&lang=ENG

### Deployments through Panurus

[Panurus](https://github.com/LFDT-Panurus/panurus) is a token layer built on
FSC. FSC views assemble, endorse and commit its token transactions. It uses
FSC's sessions to coordinate the parties to a transfer, its storage layer and
its identity services, builds on the Fabric and Chaguar platforms, and tests
with FSC's `nwo` network test harness. Panurus keeps the token logic: token
models, privacy-preserving proofs, auditing and atomic swaps. Every deployment
of Panurus therefore runs on FSC nodes.

The [Token SDK proposal][token-sdk-proposal] describes two of them. The cited
reports refer to Panurus as the Token SDK.

- Banque de France DL3S. DL3S is the Banque de France's permissioned distributed
  ledger (DLT) platform on Hyperledger Fabric. It uses the Token SDK for
  Exploratory Cash Tokens, the wholesale central bank money in its experiments.
  National central banks mint, transfer and redeem them, and atomic swaps based
  on hash time-locked contracts (HTLC) settle them against assets on another
  DLT. DL3S has underpinned more than a dozen wholesale central bank digital
  currency (CBDC) experiments with institutions such as JP Morgan, HSBC and
  several Italian banks ([ECB Eurosystem report, Annex 2][ecb-report]).
- Bank of Canada Project Samara. Samara used the Token SDK for its cash ledger,
  which held tokenized wholesale central bank deposits shared by the Bank of
  Canada, Export Development Canada (EDC), RBC and TD. A tokenized EDC bond
  settled against that cash atomically, through an HTLC-based protocol
  coordinated by Hyperledger Weaver across the bond and cash ledgers ([Bank of
  Canada staff analytical note, section 4.1.2][boc-note]).

[ecb-report]: https://www.ecb.europa.eu/press/intro/news/ecb.mipnews231213_annex2.en.pdf
[boc-note]: https://www.bankofcanada.ca/wp-content/uploads/2026/03/sap2026-8.pdf

### Other use cases

There are no known users outside tokens and CBDC. The [examples](#how-to) show
FSC applied to other multi-party processes: a sealed-bid auction, trading with
private price negotiation, ticket booking between resellers, a transparency log
run by three organizations, and a chat with no ledger.

## Effort and resources

The maintainers are listed in [`MAINTAINERS.md`](../MAINTAINERS.md):

| Name | GitHub | Organization |
| --- | --- | --- |
| Angelo De Caro | [adecaro](https://github.com/adecaro) | IBM Research |
| Marcus Brandenburger | [mbrandenburger](https://github.com/mbrandenburger) | IBM Research |
| Said Altury | [SaidAltury-ibm](https://github.com/SaidAltury-ibm) | IBM |

## How to

FSC is a Go library. An application imports it, creates a node, installs the
SDKs it needs and registers its views. The [documentation index](README.md)
covers getting started, configuration and every platform.

To build and test it:

```bash
git clone https://github.com/hyperledger-labs/fabric-smart-client.git
cd fabric-smart-client
make install-tools
make checks
make unit-tests
make examples-assettransfer         # needs Fabric binaries and Docker
```

The [examples](../examples/README.md) are complete applications, each a runnable
suite with a README that walks through the code. They live in their own Go
module, which is never released, so a demo's dependencies stay out of the
framework. CI runs every one of them. Developers who know Fabric chaincode can
start with the asset transfer example, which puts a chaincode next to the same
process written as views.

| Example | Ledger | What it shows |
| --- | --- | --- |
| Asset transfer | Fabric, Chaguar | The Fabric samples' secured asset transfer, as chaincode driven by views and as views with no business chaincode |
| Sealed-bid auction | Chaguar | Bid hashes on the ledger until the auction house reveals the winner |
| Trading | Chaguar | A market notice board, private price negotiation over a session, and an atomic multi-signed swap |
| Ticket booking | Chaguar | A promoter and two resellers, each node serving a REST API and a web page |
| Transparency log | Chaguar | A log run by three organizations, in the style of Sigstore's Rekor, where clients catch a node that rewrites an entry |
| EVM IOU | Besu | The IOU views with a Solidity contract in place of chaincode |
| Chat | None | A terminal chat between two organizations over FSC sessions |
| Signed ping pong | None | Signing and verifying messages with the identities behind a session |

The examples drove several framework features:

- typed errors for invalid transactions
- responder refusals with a reason the initiator can match
- lookups of a transaction's inputs and outputs by key
- distinguishing a missing state from a failed read
- Chaguar transaction IDs that match what the orderer checks

The integration suites under `integration/` run full networks with the `nwo`
harness and test framework behavior. The Fabric suites cover IOU, endorsers,
events, two networks, mixed networks, mixed versions, fault recovery, runtime
and channel configuration updates, and HSM-backed identities. The Chaguar suites
cover IOU, endorsers, multi-endorsement, deployment, configuration updates and
fault recovery.

## References

- Repository:
  [hyperledger-labs/fabric-smart-client](https://github.com/hyperledger-labs/fabric-smart-client)
- [Documentation index](README.md) and [Core concepts](core-concepts.md)
- [Go API reference on
  pkg.go.dev](https://pkg.go.dev/github.com/hyperledger-labs/fabric-smart-client)
- [Panurus](https://github.com/LFDT-Panurus/panurus) and
  [Chaguar](https://github.com/Chaguar/chaguar)
- [Token SDK incubation proposal][token-sdk-proposal] and [Chaguar incubation
  proposal][chaguar-proposal]
- LFDT Discord channel [#fabric-smart-client][discord]

[discord]: https://discord.com/channels/905194001349627914/945691888348967012

## Closure

FSC is ready to request graduation when it meets the [Incubation Exit
Criteria][exit-criteria] and the project-specific goals below:

- Maintainers come from at least three organizations, and no single organization
  is essential to the project.
- Every OpenSSF Scorecard check the TAC marks MUST meets its threshold,
  including Signed-Releases at 10, and the repository runs the Scorecard
  workflow.
- The OpenSSF Best Practices badge reaches Gold.
- FSC has a documentation website beyond the in-repository Markdown.
- An `ADOPTERS.md` in the repository lists the deployments in
  [Adoption](#adoption) and any that follow.

[exit-criteria]: https://lf-decentralized-trust.github.io/governance/governing-documents/project-incubation-exit.html

## Incubation entry criteria

### Maintainer community

The project has three active maintainers, all from IBM, and lists four emeritus
maintainers. Said Altury, a contributor since May 2025, became a maintainer in
November 2026.

Entering incubation needs maintainers from two organizations, and graduating
needs three (see [Closure](#closure)). The proposal is submitted once
maintainers from two organizations are listed in `MAINTAINERS.md`.

### Governance

New maintainers are onboarded following the LFDT guidelines for onboarding,
evaluating and establishing trust in new contributors. The existing maintainers
discuss each candidate and approve new maintainers.

Consumers learn about breaking changes through semantic versioning, the release
notes and the upgrade guide of each minor release (see [Backward
compatibility](#backward-compatibility)).

### Community calls

The project holds a public community call every Wednesday at 14:00 CET on the
Linux Foundation's LFX Zoom. It is listed on the [LFDT community
calendar][calendar]. The calls cover development progress, design discussions,
the roadmap and upcoming releases.

[calendar]: https://zoom-lfx.platform.linuxfoundation.org/meetings/lf-decentralized-trust?view=week

### Community communication

- Design and implementation discussions happen in public GitHub issues and pull
  requests.
- The LFDT Discord channel [#fabric-smart-client][discord] is used for questions
  and day-to-day coordination.
- The project submits annual and mid-year reports to the TAC.

### Documentation

The repository contains documentation for users (core concepts, the programming
model, each platform, configuration, upgrade guides) and for contributors
(development setup, architecture, conventions, testing, the contribution
workflow, releasing). The Go API is documented on pkg.go.dev. A documentation
website is a graduation goal (see [Closure](#closure)).

### Test coverage

Every pull request runs unit tests with the race detector and coverage reporting
to Coveralls, plus integration suites against real Fabric and Chaguar networks.
Fault-recovery tests cover crashes, restarts and lagging replicas. A
mixed-version suite checks that a node keeps working with the previous release.

### CI pipeline and release process

- GitHub Actions run linting, `go fix`, unit and integration tests, CodeQL,
  govulncheck and protobuf checks on every pull request, fuzzing nightly, and
  apidiff on pull requests to release branches.
- Dependabot keeps Go modules and GitHub Actions up to date.
- Maintainers cut releases with a documented, scripted process
  ([Releasing](dev/releasing.md)) that tags every released module with the same
  version and publishes release notes. Fixes are backported to release branches
  as patch releases.

### Security

[`SECURITY.md`](../SECURITY.md) describes how to report vulnerabilities, says
that the latest two minor releases receive security fixes, and commits to
acknowledging a report within 14 days. FSC has not been audited yet.

The OpenSSF Scorecard checks that the TAC marks MUST for incubation, as of
2026-11-23. Work on the checks below threshold is in progress.

| Check | Score | Required | Plan |
| --- | --- | --- | --- |
| License | 10 | 10 | Met |
| Dangerous-Workflow | 10 | 10 | Met |
| Code-Review | 10 | 10 | Met |
| Token-Permissions | 9 | 10 | In progress: write permissions of the pull request title workflow were scoped to its job after this scan ([pull request 2788](https://github.com/hyperledger-labs/fabric-smart-client/pull/2788)) |
| Branch-Protection | 8 | 9 | In progress: tighten the `main` and release-branch rulesets |
| Signed-Releases | Not scored | 8 | In progress: publish signed provenance with each release |
| Dependency-Update-Tool | Not reported | 10 | Dependabot is configured; confirm the score |

### Roadmap

- Grow the maintainer group to at least three organizations.
- Move the repository to an LFDT GitHub organization, coordinated with Panurus
  and Chaguar.
- Meet the Scorecard thresholds above and reach the Gold Best Practices badge.
- Publish a documentation website.
- Reach a 1.0 release with a stable public API, and release a minor at least
  once a quarter from then on.

## Open items

These need work before the proposal is submitted:

- A maintainer from a second organization, with a record of reviews and merges,
  is listed in `MAINTAINERS.md` and named in [Maintainer
  community](#maintainer-community).
- The Scorecard checks in [Security](#security) meet their thresholds.
- The Chaguar maintainers sign off.

When the proposal is submitted to the [project-proposals
repository](https://github.com/LF-Decentralized-Trust/project-proposals), its
relative links become github.com URLs, and it gets that repository's front
matter.
