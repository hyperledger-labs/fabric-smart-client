# Fabric Smart Client incubation proposal

This page is the draft of the Fabric Smart Client (FSC) proposal to enter the
_Incubation_ state of LF Decentralized Trust (LFDT). It follows the [proposal
template][template] of the LFDT Technical Advisory Council (TAC).
[Submission](#submission) lists what changes when it is submitted.

[template]: https://github.com/LF-Decentralized-Trust/project-proposals/blob/main/proposals/0000-template.md

## Sponsors

- Marcus Brandenburger <bur@zurich.ibm.com>
- Angelo De Caro <adc@zurich.ibm.com>
- Kaoutar El Khiyaoui <kao@zurich.ibm.com>
- Alessandro Sorniotti <aso@zurich.ibm.com>
- Arne Rutjes <arne.rutjesisc@nl.ibm.com>
- Gabi Zodik <zodik@il.ibm.com>
- Evan Yan <evanyan@sign.global>

## Abstract

FSC is a Go framework that gives developers a higher-level programming model
for multi-party applications on distributed ledgers, such as digital asset use
cases. Developers write a business process as a set of views, one per party,
that exchange messages over peer-to-peer sessions. FSC handles identities,
collecting the parties' approvals (endorsements), submitting transactions,
tracking when they commit, and storage. It supports Hyperledger Fabric and
Chaguar (formerly Fabric-X).

Two LFDT projects depend on FSC: Panurus (formerly the Fabric Token SDK), a
token layer that runs on FSC nodes, and Chaguar, whose endorser is built on FSC.
Through Panurus, FSC is used by central banks: in Pontes, the Eurosystem's
service for settling tokenised assets in central bank money, in the Digital Som
pilot of the National Bank of the Kyrgyz Republic, and in wholesale central bank
digital currency (CBDC) experiments at the Banque de France and the Bank of
Canada (see [Adoption](#adoption)). FSC is working toward its 1.0 release.

## Context

FSC has been a Hyperledger Lab since May 2021
([hyperledger-labs/fabric-smart-client](https://github.com/hyperledger-labs/fabric-smart-client)).
It lets developers model a business process as an interactive protocol between
parties, without writing the plumbing that ledger applications usually need:
proposal assembly, endorsement collection, commit tracking, and off-chain
channels between organizations.

Two LFDT projects build on FSC:

- [Panurus](https://github.com/LFDT-Panurus/panurus) is a token layer, brought
  to LFDT by the [Token SDK proposal][token-sdk-proposal]. [Adoption](#adoption)
  describes what it uses from FSC.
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

Upstream, FSC depends on Hyperledger Fabric and Chaguar, the ledgers it
supports. This proposal asks nothing of either project.

Downstream, [Panurus](https://github.com/LFDT-Panurus/panurus), the
[Chaguar](https://github.com/Chaguar/chaguar) endorser and the token samples in
the Fabric and Chaguar sample repositories depend on FSC. Their maintainers are
informed of this proposal.

## Motivation

In a multi-party ledger application, most of the code is plumbing around the
business logic. Each party has to build transactions, collect signatures from
the others, track whether a transaction committed, keep a local copy of the
relevant state, and talk to the other parties off-chain, all while keeping
identities and keys separate. Each team writes this code again for each ledger.

FSC's main contribution is a higher-level programming model that moves this work
into the framework and makes digital asset use cases simpler to build. A
business process, such as issuing, transferring or exchanging an asset between
organizations, becomes a set of views: the initiator runs one view, and each
responder runs a matching view, connected through a session. Developers write
each party's view as ordinary sequential code that says what the party checks,
signs and agrees to, and FSC follows the process across the organizations, turns
it into ledger transactions, collects the approvals and tracks when they commit.
The ledger-specific steps (endorsement on Fabric, submission to the Chaguar
committer) sit behind a platform interface, so the same model works on more than
one ledger. Panurus writes its token transfers, audits and atomic swaps as views
on FSC.

For example, two organizations that trade an asset can negotiate its price with
a pair of views. Offers and counteroffers travel only between their two nodes,
and neither side learns the other's limit. Once they agree, they build one
transaction that both sign, and only that transaction goes on the ledger, so
other participants see the agreed trade but not the negotiation.

New ledgers and new implementations of FSC's components, such as a database or a
communication layer, plug in through the same modules and driver interfaces that
FSC uses for its own (see [Architecture](#architecture)), without changes to the
framework. Because FSC is a Go library, an organization embeds the node in its
own application, next to the services, databases and key stores it already runs,
instead of operating a separate middleware.

FSC fits inside neither Panurus nor Chaguar. Panurus is FSC's largest user, but
its scope is tokens: issuing, transferring, auditing, and privacy-preserving
token models. A general framework for multi-party applications falls outside
that scope. Chaguar is a ledger, while FSC is designed to serve several: it
supports Fabric and Chaguar, and its extension points let an application connect
to other ledgers, such as an Ethereum Virtual Machine (EVM) network (see [Other
ledgers](#other-ledgers)).

FSC also differs from other LFDT projects for multi-party applications.
Hyperledger FireFly is a middleware stack that applications call through its
API, with connectors for ledgers, tokens and private data exchange. FSC is a
library: each party's business logic runs inside its FSC node as views, and the
views build and endorse the ledger transactions themselves. Paladin adds privacy
to EVM ledgers and runs next to a Besu node, while FSC targets the endorsement
models of Fabric and Chaguar. FSC provides no private EVM contracts; its Besu
example shows the extension points, not an alternative to Paladin.

Moving FSC into incubation would:

- Let the programming model develop as a project of its own, with its own
  roadmap and community, for digital asset applications beyond tokens.
- Put FSC under the same lifecycle, security and annual-review requirements as
  the two LFDT projects that depend on it.
- Make it easier for organizations to judge whether FSC is safe to build on,
  and for partners and maintainers from new organizations to join (see
  [Maintainer community](#maintainer-community)).

## Status

FSC is a Hyperledger Lab and requests to enter the _Incubation_ state.

### Project statistics

Figures as of 2026-12-22, over the last 12 months unless noted.

| Metric | Value |
| --- | --- |
| First commit | 2021-05-28 |
| Merged pull requests | 1020 |
| Commits on `main` | 1032 |
| Releases | 35 |
| Tags since 2021, across all released modules | 123 |
| Latest release | [v0.33.0](https://github.com/hyperledger-labs/fabric-smart-client/releases/tag/v0.33.0) (2026-12-18) |
| Stars / forks | 77 / 90 |
| License | Apache-2.0 |

Since September 2026 FSC has released a minor version roughly every week or two
(v0.23.0 to v0.33.0), plus patch releases from release branches.

### Contributors

24 people authored merged pull requests in the last 12 months, and 52 people
have contributed commits since the project started. By organization, as stated
on the authors' GitHub profiles (Sign is the company of sponsor Evan Yan), and
without the 52 pull requests by bots:

| Organization | Authors | Merged pull requests |
| --- | --- | --- |
| IBM | 4 | 781 |
| tripotreat | 1 | 31 |
| Sign | 1 | 10 |
| Supra | 1 | 8 |
| Other or no organization stated | 17 | 138 |

### Security and quality signals

| Signal | Value |
| --- | --- |
| [OpenSSF Scorecard](https://scorecard.dev/viewer/?uri=github.com/hyperledger-labs/fabric-smart-client) | 9.7 / 10 (2026-12-22) |
| [OpenSSF Best Practices](https://www.bestpractices.dev/projects/4960) | Silver |
| Static analysis | CodeQL, golangci-lint and govulncheck on every pull request |
| Fuzzing | Fuzz targets run nightly |
| API compatibility | apidiff on every pull request to a release branch |
| Commit hygiene | Developer Certificate of Origin (DCO) sign-off enforced, Conventional Commits pull request titles |

### Adoption

Through Panurus, FSC is used by central banks for digital currency and for
settling tokenised assets:

| Deployment | Stage | What it does | Source |
| --- | --- | --- | --- |
| [Pontes](#pontes), Eurosystem, delivered by the Banque de France | Live since September 2026 | Settlement of wholesale tokenised asset transactions in central bank money | [ECB press release][ecb-pontes] |
| [Digital Som](#digital-som), National Bank of the Kyrgyz Republic | Pilot | National digital currency for everyday payments, on Chaguar | Sign, the delivering company; [NBKR][nbkr-digital-som] |
| [Banque de France DL3S](#banque-de-france-dl3s) | Wholesale CBDC experiments | Exploratory Cash Tokens and delivery-versus-payment (DvP) settlement, on Fabric | [ECB Eurosystem report, Annex 2][ecb-report] |
| [Bank of Canada Project Samara](#bank-of-canada-project-samara) | Wholesale CBDC experiment | Tokenized wholesale Canadian dollars (W-CAD) and HTLC-based atomic swaps | [Bank of Canada staff analytical note, section 4.1.2][boc-note] |

[Panurus](https://github.com/LFDT-Panurus/panurus) is a token layer built on
FSC. FSC views assemble, endorse and commit its token transactions. It uses
FSC's sessions to coordinate the parties to a transfer, its storage layer and
its identity services, builds on the Fabric and Chaguar platforms, and tests
with FSC's `nwo` network test harness. Panurus keeps the token logic: token
models, privacy-preserving proofs, auditing and atomic swaps. Every deployment
of Panurus therefore runs on FSC nodes.

#### Pontes

The Eurosystem launched [Pontes][ecb-pontes] on 21 September 2026. It settles
wholesale transactions in tokenised assets in central bank money. An initial
group of banks and DLT operators, among them Deutsche Bank, Société Générale and
Clearstream, completed onboarding at launch, and full implementation is expected
by 2028. The Banque de France has built its part of Pontes on Panurus and FSC.

[ecb-pontes]: https://www.ecb.europa.eu/press/pr/date/2026/html/ecb.pr260921~e754847a7b.en.html

#### Digital Som

Evan Yan of Sign, the company delivering the Digital Som for the National Bank
of the Kyrgyz Republic, describes the deployment:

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

#### Banque de France DL3S

The [Token SDK proposal][token-sdk-proposal] also describes this deployment and
Project Samara.

DL3S is the Banque de France's permissioned distributed ledger technology (DLT)
platform on Hyperledger Fabric. It uses the Token SDK for Exploratory Cash
Tokens, the wholesale central bank money in its experiments. National central
banks mint, transfer and redeem them, and atomic swaps based on hash time-locked
contracts (HTLC) settle them against assets on another DLT. DL3S has underpinned
more than a dozen wholesale central bank digital currency (CBDC) experiments
with institutions such as JP Morgan, HSBC and several Italian banks ([ECB
Eurosystem report, Annex 2][ecb-report]).

[ecb-report]: https://www.ecb.europa.eu/press/intro/news/ecb.mipnews231213_annex2.en.pdf

#### Bank of Canada Project Samara

Samara used the Token SDK for its cash ledger, which held tokenized wholesale
central bank deposits shared by the Bank of Canada, Export Development Canada
(EDC), RBC and TD. A tokenized EDC bond settled against that cash atomically,
through an HTLC-based protocol coordinated by Hyperledger Weaver (now part of
Hyperledger Cacti) across the bond and cash ledgers ([Bank of Canada staff
analytical note, section 4.1.2][boc-note]).

[boc-note]: https://www.bankofcanada.ca/wp-content/uploads/2026/03/sap2026-8.pdf

#### Other use cases

In 2021, the Fabric Private Chaincode project built its [Institutional Review
Board (IRB) demo][irb-demo] on FSC and presented it at Hyperledger Global Forum.
In the demo, a data provider, an experimenter and an investigator run a clinical
study on confidential patient data, and FSC views carry the interactions between
them: registering data and consent, approving an experiment and running it.

[irb-demo]: https://github.com/hyperledger/fabric-private-chaincode/tree/main/samples/demos/irb

The official samples of both ledgers include a token application on Panurus and
FSC. In both, issuer and owner nodes run FSC and issue, transfer and redeem
tokens through a REST API. The [Fabric sample][fabric-samples-tokens] adds an
auditor that approves every transaction. The [Chaguar
sample][chaguar-samples-tokens] adds an endorser node, locks tokens with HTLCs
and connects to both Chaguar and Fabric networks.

[fabric-samples-tokens]: https://github.com/hyperledger/fabric-samples/tree/main/token-sdk
[chaguar-samples-tokens]: https://github.com/Chaguar/samples/tree/main/tokens

The [examples](../examples/README.md) show FSC applied to other multi-party
processes: a sealed-bid auction, trading with private price negotiation, ticket
booking between resellers, a transparency log run by three organizations, and a
chat with no ledger.

## Solution

### Programming model

An FSC application runs on an FSC node. A node hosts views: Go types that
implement one party's side of a business process. An initiator view opens a
session to another node, and that node runs the responder view registered for
the initiator. The two exchange messages over the session until the protocol
completes. Views can call other views, so a complex process is made of smaller,
reusable steps. The [programming model
guide](platform/view/programming-model.md) describes it in full.

A business process between organizations is a state machine spread across them:
in each state, a party waits for a message from another party, checks it, and
answers or moves on. In FSC, each party's side is a view written as ordinary
sequential code. It sends a message over a session, waits for the reply, checks
it and continues, and FSC delivers each message to the view that waits for it.
In the price negotiation from [Motivation](#motivation), the two views follow
the offers, the counteroffers and the final transaction step by step.

The diagram compares the two models for the sale of an asset. With chaincode on
Fabric, the buyer and the seller call a shared contract, and every step of the
negotiation (offer, bid, accept) is a ledger transaction. With FSC, the views on
the nodes of the buyer and the seller negotiate over a session, and only the
sale, one transaction that both sign, goes on the ledger.

![Two models for selling an asset. Chaincode: the buyer and the seller call a
sale chaincode, which records an offer, a bid and an acceptance on the ledger.
FSC: the FSC nodes of the buyer and the seller exchange offers and
counteroffers, and only the sale, signed by both, goes on the
ledger](imgs/chaincode-vs-views.svg)

### Architecture

An FSC node is assembled from modules: the view platform, which every node has,
and one module per ledger, such as Fabric or Chaguar. An application installs
only the modules it needs, so a node that uses only the view platform carries no
ledger code, and one node can connect to several networks at once. The Chaguar
platform builds on the Fabric platform and replaces only what differs on
Chaguar, such as transaction processing and finality.

![An FSC node: application views on the Chaguar, Fabric and View platforms,
above the storage drivers (memory, SQLite, PostgreSQL), the KMS drivers and the
P2P hosts (WebSocket, libp2p). A client or administrator calls the node over
gRPC or REST; the Chaguar platform connects to a Chaguar network (committer,
orderer), the Fabric platform to a Fabric network (peers, ordering service),
the P2P hosts to other FSC nodes, the storage drivers to a database and the KMS
drivers to an HSM or KMS](imgs/fsc-overview.svg)

The main components sit behind driver interfaces, so an application picks the
implementation that fits its deployment or brings its own:

| Component | Implementations in FSC |
| --- | --- |
| Storage | In-memory, SQLite and PostgreSQL, with versioned schema migrations |
| Peer-to-peer communication | WebSocket and libp2p |
| Identities and keys | X.509 and Idemix (anonymous credentials), with keys in software or in a hardware security module (HSM); KMS drivers load the node's own key |
| Ledgers | Fabric and Chaguar platforms, whose parts, such as chaincode handling on Fabric, can be replaced |
| Monitoring | Prometheus metrics and OpenTelemetry tracing |

### Transactions, identity and confidentiality

FSC uses each ledger's own transaction model. On Fabric, a view assembles a
transaction, collects endorsements from the parties named in the endorsement
policy, submits it to the ordering service and waits for finality, the point at
which the transaction is committed. On Chaguar, endorsements come from FSC
endorser nodes and the transaction goes to the committer. Data shared between
parties goes over sessions, not the ledger, so parties outside the process do
not see it. Each node keeps its own identities and keys.

FSC ships ready-made views for the common steps, such as collecting
endorsements, endorsing a transaction as a responder, submitting it and waiting
for finality, so an application builds its process from them and writes only its
own business checks. The Chaguar examples use the same views as the Fabric ones.

### Other ledgers

An application connects FSC to another ledger through FSC's extension points: an
SDK that the application installs registers its own services on the node, and
views use them next to FSC's sessions, identities and storage. The view platform
needs nothing ledger-specific.

The [EVM IOU example](../examples/evmiou/README.md) shows this with Hyperledger
Besu, an Ethereum client. The borrower, lender and approver nodes negotiate over
FSC sessions as in FSC's Fabric IOU (I owe you) suite, and a Solidity contract
on Besu checks their EIP-712 typed-data signatures and applies the result. All
of its EVM code lives in the example, outside FSC's platform code.
CI runs it against a Besu development node. Panurus' EVM network support builds
on the same extension points. The Panurus maintainers agree with this scope: FSC
provides the extension points, and EVM network integration lives with the
project that needs it.

### Backward compatibility

FSC follows semantic versioning and releases regularly. Before 1.0, a minor
release can change APIs and storage formats, and each one comes with an upgrade
guide. The two latest minor releases are supported and receive fixes, security
fixes included (see [Releasing](dev/releasing.md)). A node works with nodes of
the previous release, so the organizations in a network can upgrade one at a
time (see [Rolling upgrades](upgrade/rolling-upgrade.md)).

### Licensing and trademarks

All FSC code is licensed under Apache-2.0. Dependencies are reviewed for license
compatibility when they are added. Automated checks enforce the rules on every
change: each source file must carry a license header, and each commit must carry
a Developer Certificate of Origin (DCO) sign-off, in which the contributor
confirms the right to submit the code.

The name "Fabric Smart Client" is not trademarked by any contributing company.
FSC supports more ledgers than Fabric, so once the proposal is approved the
project will get its own name, chosen together with the LFDT staff.

### Out of scope

- Ledger functions such as consensus, ordering, validation and performance stay
  with Fabric, Chaguar and the other ledgers. FSC is a client and endorser
  framework.
- Token logic belongs to Panurus.

## Effort and resources

The maintainers, listed in [`MAINTAINERS.md`](../MAINTAINERS.md), are committed
to:

- continuing FSC's development and maintenance: bug fixes, new features,
  documentation and releases;
- running the project's CI pipelines (GitHub Actions with unit and integration
  tests, CodeQL, golangci-lint and coverage reporting) and its weekly community
  call.

| Name | GitHub |
| --- | --- |
| Angelo De Caro | [adecaro](https://github.com/adecaro) |
| Marcus Brandenburger | [mbrandenburger](https://github.com/mbrandenburger) |
| Said Altury | [SaidAltury-ibm](https://github.com/SaidAltury-ibm) |

Adopters such as Sign contribute code, use cases and feedback.

## How to

FSC is a Go library. An application imports it, creates a node, installs the
SDKs it needs and registers its views. The [documentation index](README.md)
covers getting started, configuration and every platform.

The [examples](../examples/README.md) are complete, runnable applications, each
with a README that walks through the code. CI runs every one of them.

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

### Presentations

Fabric-X is Chaguar's former name, and the Fabric Token SDK is Panurus' former
name.

| Date | Title | What it shows |
| --- | --- | --- |
| 2026-11-12 | [Building Privacy Preserving Token Applications Using Panurus](https://www.youtube.com/watch?v=_90DwPcMDhM) (LFDT webinar) | Panurus, which grew out of the Fabric Token SDK and runs on FSC's nodes and views |
| 2026-01-28 | [LF Decentralized Trust Member Summit, Maintainer Days](https://www.lfdecentralizedtrust.org/member-summit-10th-anniversary) | FSC presented to the maintainers of LFDT projects |
| 2025-10-21 | [Fabric-X Programming Model & Application Development](https://www.youtube.com/watch?v=D086vrb9GeU) (Fabric-X meetup series) | The Fabric-X programming model and its endorsement phase, built on FSC, with hands-on examples |
| 2025-06-12 | [Fabric-X for Regulated Digital Assets: Hyperledger Fabric's New Contribution](https://www.youtube.com/watch?v=gdQh-mNKSKA) (webinar with IBM) | Fabric-X, with FSC nodes running the parties' side of digital asset workflows |
| 2023-10-12 | [How to Create a Currency Management Application and Deploy it](https://www.youtube.com/watch?v=PX9SDva97vQ) (Fabric Token SDK tutorial) | A token application built step by step on FSC views and nodes |
| 2022-10-07 | [Fabric Private Chaincode: Enhancing Privacy in Hyperledger Fabric with Confidential Computing](https://www.youtube.com/watch?v=zx6ZNjS7T3M) | Confidential chaincode execution and its FSC integration at the time, which FSC has since removed |
| 2021-06 | [Bringing Trust and Privacy-Preserving Smart Contracts to Clinical Trials in Healthcare](https://www.youtube.com/watch?v=MU4BpZp8A1Y) (Hyperledger Global Forum 2021) | The IRB demo in [Other use cases](#other-use-cases), with FSC views carrying the interactions between the parties |

## Closure

FSC is ready to request graduation when it meets the [Incubation Exit
Criteria][exit-criteria] and the project-specific goals below:

- Maintainers come from at least three organizations, and no single organization
  is essential to the project.
- Every OpenSSF Scorecard check the TAC marks MUST meets its threshold,
  including Signed-Releases at 10 (incubation requires 8).
- The OpenSSF Best Practices badge reaches Gold.
- FSC has a documentation website beyond the in-repository Markdown.
- An `ADOPTERS.md` in the repository lists the deployments in
  [Adoption](#adoption) and any that follow.

[exit-criteria]: https://lf-decentralized-trust.github.io/governance/governing-documents/project-incubation-exit/

## Incubation entry criteria

### Maintainer community

FSC has three active maintainers, all at IBM, and four emeritus maintainers.
Contributors from outside IBM authored about one in five merged pull requests in
the last 12 months (see [Contributors](#contributors)), and the maintainers are
mentoring candidates from other organizations toward maintainership.

To bring in maintainers from new organizations, the project uses what LFDT
offers, such as meetups, hackathons like the one planned for early 2027 and the
LF Decentralized Trust Mentorship Program, and works directly with users and
adopters. Like other projects that entered incubation with their maintainers in
one organization, FSC aims for two maintaining organizations
during incubation and three for graduation (see [Closure](#closure)).

### Governance

On acceptance, FSC adopts the standard LFDT single-project technical charter, as
Panurus has, and its maintainers form the Technical Steering Committee (TSC).

New maintainers are onboarded following the LFDT guidelines for onboarding,
evaluating and establishing trust in new contributors. The existing maintainers
discuss each candidate and approve new maintainers.

Consumers learn about breaking changes through semantic versioning, the release
notes and the upgrade guide of each minor release (see [Backward
compatibility](#backward-compatibility)).

### Community calls

The project holds a public community call every Wednesday at 14:00 Central
European Time (CET/CEST) on the Linux Foundation's LFX Zoom. It is listed on the
[LFDT community calendar][calendar]. The calls cover development progress,
design discussions, the roadmap and upcoming releases.

[calendar]: https://zoom-lfx.platform.linuxfoundation.org/meetings/lf-decentralized-trust?view=week

### Community communication

- Design and implementation discussions happen in public GitHub issues and pull
  requests.
- The LFDT Discord channel [#fabric-smart-client][discord] is used for questions
  and day-to-day coordination.
- Once incubated, the project will submit annual and mid-year reports to the
  TAC.

### Documentation

The repository contains documentation for users (core concepts, the programming
model, each platform, configuration, upgrade guides) and for contributors
(development setup, architecture, conventions, testing, the contribution
workflow, releasing). The Go API is documented on pkg.go.dev. A documentation
website is a graduation goal (see [Closure](#closure)).

### Test coverage

Every pull request runs unit tests with the race detector, with coverage
reported to Coveralls and shown on the repository README, plus integration
suites against real Fabric and Chaguar networks. Fault-recovery tests cover
crashes, restarts and lagging replicas. A mixed-version suite checks that a node
keeps working with the previous release.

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

The table lists the OpenSSF Scorecard checks that the TAC marks MUST for
incubation, with scores from the scan of 2026-12-22. A workflow in the
repository runs the scan weekly. Work on the checks below threshold is in
progress.

| Check | Score | Required | Plan |
| --- | --- | --- | --- |
| License | 10 | 10 | Met |
| Dangerous-Workflow | 10 | 10 | Met |
| Code-Review | 10 | 10 | Met |
| Token-Permissions | 10 | 10 | Met |
| Branch-Protection | 8 | 9 | In progress: tighten the `main` and release-branch rulesets |
| Signed-Releases | Not scored (no signed release artifacts yet) | 8 | In progress: publish signed provenance with each release |
| Dependency-Update-Tool | 10 | 10 | Met |

### Roadmap

Release planning is public. Each release has a tracking issue, and the one for
[1.0](https://github.com/hyperledger-labs/fabric-smart-client/issues/2861)
lists what remains before it. Over the next 12 to 24 months:

- Release 1.0 with a stable public API after a series of release candidates,
  then release minor versions regularly.
- Run a community hackathon in early 2027 on the 1.0 release candidate, to get
  feedback from new users and new examples from the community.
- Follow the Chaguar roadmap in FSC's Chaguar platform, including Chaguar's own
  EVM support and other new features. Other EVM networks connect through the
  extension points (see [Other ledgers](#other-ledgers)).
- Grow the maintainer group with maintainers from new organizations.
- Support further ledgers through the extension points, as the [EVM IOU
  example](../examples/evmiou/README.md) does for Besu.
- Add more examples and improve the tooling and documentation.
- Collect case studies of deployments in an `ADOPTERS.md`.
- Meet the Scorecard thresholds above and reach the Gold Best Practices badge.
- Move the repository to an LFDT GitHub organization, coordinated with Panurus
  and Chaguar.

## Submission

When the proposal is submitted to the [project-proposals
repository](https://github.com/LF-Decentralized-Trust/project-proposals), its
relative links become github.com URLs, the images in [Programming
model](#programming-model) and [Architecture](#architecture) are copied with it,
and it gets that repository's front matter.
