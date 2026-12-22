# Fault-recovery tests

The fault-recovery suites take parts of a running network down (FSC nodes,
peers, orderers, the Chaguar committer, Postgres, network links) and check that
FSC either recovers on its own or fails within a bounded time with an error the
caller sees. This page describes the calls that inject faults, the two suites
and their targets, the specs and helpers they share, and the rules a spec on a
shared network follows. How to create a suite in the first place is in
[Authoring Integration Tests](authoring.md).

## Fault primitives

nwo runs every FSC node, Fabric peer and Fabric orderer as its own process, so a
test can take one down while the rest of the network keeps running. Each call
returns once the component is gone or ready again, so no `time.Sleep` is needed
around it.

| Call                                                                                            | Effect                                                                                                                                                                                                                                                                                       |
| ----------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `StopFSCNode(id)` / `StartFSCNode(id)`                                                          | SIGTERM the node and wait for exit / start it again and wait for readiness                                                                                                                                                                                                                   |
| `KillFSCNode(id)`                                                                               | SIGKILL the node, as a crash would; restart with `StartFSCNode`                                                                                                                                                                                                                              |
| `PauseFSCNode(id)` / `ResumeFSCNode(id)`                                                        | SIGSTOP / SIGCONT the node: it keeps its process and connections but falls behind, e.g. a replica while another commits                                                                                                                                                                      |
| `MigrateFSCNode(id, flags...)`                                                                  | run `node migrate` with flags such as `--check`, `--contract` or `--forget-opener` for a stopped node or replica                                                                                                                                                                             |
| `StopPeer(name)` / `StartPeer(name)`                                                            | the same as `StopFSCNode` / `StartFSCNode` for a Fabric peer, e.g. `Org1_peer_0`                                                                                                                                                                                                             |
| `StopOrderer(name)` / `StartOrderer(name)`                                                      | the same for a Fabric orderer, e.g. `orderer`                                                                                                                                                                                                                                                |
| `StopPostgres(dbName)` / `StartPostgres(dbName)`                                                | `docker stop` / `docker start` the Postgres container nwo started for `postgrestest.WithDBName(dbName)`; data and port survive                                                                                                                                                               |
| `nwochaguar.GetPlatform(ii).StopCommitter(names...)` / `StartCommitter(names...)`               | stop / restart the services of the named Chaguar committers, every committer with no name; see [Chaguar committer](#chaguar-committer)                                                                                                                                                       |
| `nwochaguar.GetPlatform(ii).StopOrdererParty(party, role)` / `StartOrdererParty(party, role)`   | stop / restart one node of an Arma party, such as party 4's router; see [Arma orderer](#arma-orderer)                                                                                                                                                                                        |
| `nwochaguar.GetPlatform(ii).DataBlockSource(name)`                                              | the Arma party whose assembler the named committer's sidecar pulls blocks from; see [Arma orderer](#arma-orderer)                                                                                                                                                                            |
| `nwochaguar.GetPlatform(ii).ConsenterCommittedSince(party, t)`                                  | whether the consenter of an Arma party has committed a decision since `t`, which shows that the leader reaches it again; see [Arma orderer](#arma-orderer)                                                                                                                                   |
| `nwochaguar.GetPlatform(ii).PauseOrdererParty(party, role)` / `ResumeOrdererParty(party, role)` | SIGSTOP / SIGCONT one node of an Arma party, as a hung node; see [Arma orderer](#arma-orderer)                                                                                                                                                                                               |
| `common.Proxy` `Partition()` / `Heal()` / `SetLatency(d)`                                       | cut, restore or slow a link through a fault proxy; see [Partitions and latency](#partitions-and-latency)                                                                                                                                                                                     |
| `common.Proxy` `CloseConnections()`                                                             | close both sides of every connection the proxy forwards and keep accepting new ones, as a load balancer does on an idle timeout or a restart; on a partitioned proxy the closed connections end at once too, and new ones are held until `Heal()`; see [Replicated nodes](#replicated-nodes) |
| `faultrecovery.ReplicaProxies` `Cut(replica)` / `Heal(replica)`                                 | cut / restore one link of one replica, such as `bob.0`: `Cut` partitions the proxies a suite put in front of it, then closes the connections they forward, so the replica's streams end at once and every reconnect hangs until `Heal`; see [Replicated nodes](#replicated-nodes)            |
| `EventuallyConnectionState(node, conn, want, timeout)`                                          | poll the node's `/metrics` until every `fsc_connection_state` series that `conn` (an `fsc.Connection`) selects is `want`; see [Connection state](#connection-state)                                                                                                                          |
| `WebClient(node).Ready()`                                                                       | `nil` once the node's `GET /readyz` answers 200                                                                                                                                                                                                                                              |

The calls without a receiver are methods of `*integration.Infrastructure`.

Peer and orderer names must be unique across the Fabric networks of the
topology; the call fails otherwise. A Fabric topology may list several orderers
(see
[Choosing the Fabric consensus](authoring.md#choosing-the-fabric-consensus));
every one of them joins each channel at startup. Startup returns once each
channel of an etcdraft network has a raft leader (a SmartBFT channel has no
leader election to wait for) and every peer discovers all the others through
gossip.

An FSC node's delivery that lost its peer reconnects after a random delay below
a bound that starts at `delivery.sleepAfterFailure`, which nwo sets to `1s`, and
doubles with each failed attempt up to one minute (see the `delivery` keys of a
channel in [Node configuration](../../configuration.md)). The node keeps its
gRPC connection to the peer across reconnects, and gRPC spaces its own redials
from one second, growing by 1.6 each time up to two minutes; until the next
redial, an attempt fails at once with the last error even if the peer is back.
After a restart of a few seconds both delays stay at a few seconds, but a longer
outage lets them grow. A spec that restarts a peer therefore waits for the next
commit, finality or delivery state with `faultrecovery.RecoveryTimeout`, not one
minute.

### Chaguar committer

Every organization with a peer in a Chaguar network runs a committer, named
`CommitterName(org)` (`Org2_committer_0`), in a container of its own with its
own database, and each FSC node uses its own organization's committer. All
committers read from one orderer in a separate container, the mock orderer
unless the topology asks for Arma (see [Arma orderer](#arma-orderer));
[Chaguar committers in integration tests](chaguar-committers.md) covers the
topology options.

`nwochaguar.GetPlatform(ii).StopCommitter(names...)` and
`StartCommitter(names...)` stop and restart the services of the named
committers, every committer when no name is given, so a spec can take one
organization's committer down while the others keep committing. The databases
and the orderer keep running. Start waits until the sidecar and query services
accept connections, and fails at once if the services exit first; a transaction
ordered after that commits. The mock orderer holds its blocks in memory only, so
a spec cannot restart it.

`CommitterFailoverTopology` adds a second committer to Org2, `Org2_committer_1`,
so bob and charlie list both under `notificationService.endpoints` and
`queryService.endpoints`. Its spec, "fails over to the organization's second
committer", stops `Org2_committer_0` while bob waits for the finality of three
transactions, orders them, and checks that bob settles them, that a ledger call
succeeds, and that his notification and query connections to the second
committer report `Connected`; the ledger call shows the ledger API follows the
node to the second committer too. `faultrecovery.CommitterEndpoints` of
`integration/chaguar/faultrecovery` returns a committer's two addresses, to
select its series with the `Endpoint` field of `fsc.Connection`. The main
network keeps one committer per organization, because there stopping Org2's
committer must leave bob without one.

### Arma orderer

`ArmaTopology` orders through Arma, Chaguar's BFT ordering service, in place of
the mock orderer: four parties, so one may fail, each running a router, a
batcher, a consenter and an assembler. All sixteen nodes run in one container of
the `ghcr.io/chaguar/orderer-test-node` image, which takes the mock orderer's
name and network alias. nwo writes the shared and per-node configuration, and
the nodes boot from the network's config block. FSC nodes broadcast to the
routers, and the committers pull blocks from the assemblers. Use it for a spec
about the ordering service itself; the mock orderer starts faster and is enough
for everything else.

`nwochaguar.GetPlatform(ii).StopOrdererParty(party, role)` stops one node, such
as `arma.RoleRouter` of party 4, with SIGTERM and waits for it to exit.
`StartOrdererParty` starts it again from its ledger in the container and waits
for its health endpoint. `PauseOrdererParty` and `ResumeOrdererParty` suspend
and resume a node: its connections stay open and nothing answers on them.

A sidecar pulls blocks from one assembler it picks at random, and only headers
from the others. `DataBlockSource(name)` returns the party of the assembler the
named committer's sidecar pulls blocks from, so a spec can stop that one.

A restarted consenter answers its health endpoint, and has caught up on blocks,
before the leader reaches it again, because the other consenters keep sending to
the stream that broke while it was down until they redial it.
`ConsenterCommittedSince(party, t)` reports whether the consenter of party has
committed a decision since `t`. A spec that needs the restarted consenter in the
quorum orders transactions until it has, then faults another consenter.

The Arma specs check that ordering goes on while a router or a consenter is
down, that a broadcast does not wait for a hung router, and that blocks keep
arriving while the assembler a sidecar pulls them from is down. The router and
consenter specs fault party 4, because party 1 leads consensus at the start and
party 2 runs the primary batcher, so faulting either would also test a leader
change.
`fsc.Connection{Component: "orderer", Endpoint: <router address>}` selects an FSC
node's broadcast connection to one router.

## The fault-recovery suites

Fault scenarios go in `integration/fabric/faultrecovery` and
`integration/chaguar/faultrecovery`. Each suite is split by `Describe` label
into several targets, which CI runs as parallel jobs:

| Target                                     | Label                | Network                                                     |
| ------------------------------------------ | -------------------- | ----------------------------------------------------------- |
| `fabric-faultrecovery`                     | none of the others   | the main network                                            |
| `fabric-faultrecovery-crash`               | `crash`              | the main network                                            |
| `fabric-faultrecovery-postgres-outage`     | `postgres-outage`    | the main network, with a shortened commit retry budget      |
| `fabric-faultrecovery-replication`         | `replication`        | replicated nodes, see [Replicated nodes](#replicated-nodes) |
| `fabric-faultrecovery-partition`           | `partition`          | the main network behind fault proxies                       |
| `fabric-faultrecovery-bft`                 | `bft`                | four SmartBFT orderers (`BFTTopology`)                      |
| `fabric-faultrecovery-rotation`            | `rotation`           | the main nodes, bob with an alias (`RotationTopology`)      |
| `chaguar-faultrecovery`                    | none of the others   | the main network                                            |
| `chaguar-faultrecovery-crash`              | `crash`              | the main network                                            |
| `chaguar-faultrecovery-replication`        | `replication`        | replicated nodes                                            |
| `chaguar-faultrecovery-partition`          | `partition`          | the main network behind a fault proxy                       |
| `chaguar-faultrecovery-committer-failover` | `committer-failover` | Org2 runs two committers (`CommitterFailoverTopology`)      |
| `chaguar-faultrecovery-rotation`           | `rotation`           | the main nodes, bob with an alias (`RotationTopology`)      |
| `chaguar-faultrecovery-arma`               | `arma`               | the main nodes, ordered by Arma (`ArmaTopology`)            |

Both suites run the FSC nodes alice and bob on Postgres, and charlie, a second
responder in Org2, on SQLite, the default persistence. The Fabric suite adds
three raft orderers, named in its `Orderers`. Both Fabric topologies give Org2,
bob's organization, the two peers in `Org2Peers`. Bob's delivery reports each
peer it has used as a `fsc_connection_state` series of its own, and sets the one
it left `disconnected`, so a spec that checks bob's delivery after a peer fault
looks at the one series that is not.

To list the scenarios a target runs, pass its label filter to a dry run, for
example
`cd integration/fabric/faultrecovery && ginkgo --dry-run -v --label-filter=crash`.

### Outages on one of several networks

A node on several networks keeps a delivery or notification stream, orderer
connections and a vault per network, so an outage on one network must leave the
others working. The suites whose nodes join two networks check this rather than
the fault-recovery suites, which run one network each:

| Spec                                                             | Suite              | Fault                              |
| ---------------------------------------------------------------- | ------------------ | ---------------------------------- |
| "keeps committing on alpha while beta's peers are down"          | `fabric-twonets`   | `StopPeer` on every peer of `beta` |
| "keeps committing on Fabric while the Chaguar committer is down" | `fabric-mixednets` | `StopCommitter` on `fx`            |

Each spec selects the broken network's connection with the `Network` field of
`fsc.Connection`, expects it `Reconnecting` while the other network's stays
`Connected` and a transaction commits there, then restarts the component and
expects a transaction to commit on the network that was down.

### Sharing one network

The specs in the main `Describe` of each faultrecovery suite share one network
(`faultrecovery.ShareNetwork`, in an `Ordered, ContinueOnFailure` container), so
the network is set up once rather than per spec. A spec there must leave the
network healthy: restart every node it stops or kills, bring back every
database, and leave the node configuration alone. After a spec fails, the
network is rebuilt before the next one.

A spec that passes must also leave no sessions or view contexts behind: after
its own `DeferCleanup`s, every FSC node and replica must hold, within
`SessionCloseTimeout`, no more `fsc_view_comm_sessions` and
`fsc_view_viewservice_contexts` than before it, or the spec fails. A spec may
restart a node it killed in a `DeferCleanup`.

A spec that changes the network for good may share it only as the last spec of
an `Ordered` container, which runs its specs in declaration order. Specs that
change the configuration before the network starts (such as `SetCommitRetries`
or `SetFinalityWaitTimeout`) go in a `Describe` of their own with its own
generator, which can again use `ShareNetwork`. To run that `Describe` as a
parallel CI job, label it, give the label its own target in the `Makefile`, and
exclude the label in the default target's negative filter. The Fabric suite's
`postgres-outage` `Describe` and the `fabric-faultrecovery-postgres-outage`
target are the example; its failover spec is last because it points bob at
another database.

## Shared specs

What the two suites share lives in `integration/fabric/common/faultrecovery`:
the nodes, their views, the specs both suites run, and the helpers that drive
them. A view or helper both suites need goes there.

| Spec group                        | What it registers                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| --------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CrashSpecs(s, responder)`        | the crash and catch-up specs, with `responder` as the node that crashes. They kill the responder after it endorsed, again while it catches up, and under load, and kill alice after she broadcast a transaction and before she saw it final. Each name ends in `(<responder>)` and carries the `crash` label; both suites call it for bob and for charlie, so a node on SQLite is crashed as well as one on Postgres.                                                                                                                   |
| `ClientSpecs(s)`                  | how alice's gRPC and web view clients behave across a restart of her node, and a call bob's responder is blocked in, canceled through each client: the call fails with the cancellation and bob frees the responder's view context                                                                                                                                                                                                                                                                                                      |
| `ViewSpecs(s)`                    | called once per suite: a view with two responders, bob and charlie, while charlie is down; it must fail within `SessionCloseTimeout`, and bob must release his half                                                                                                                                                                                                                                                                                                                                                                     |
| `DependencySpecs(s, dbPrefix)`    | take down bob's Postgres database, `DBName(dbPrefix, "bob")`, and bring it back                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `HostileSpecs(s)`                 | a bob that changes the transaction before endorsing it; alice must reject the endorsement                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `FailoverSpecs(s, conn, proxies)` | on `ReplicatedFSCTopology`: kill the replica of bob that holds alice's connection through bob's load balancer, have the load balancer drop the connection with both replicas up, or cut that replica's delivery while the other keeps up; `conn` is the connection a replica receives commits on, block delivery on Fabric and the notification stream on Chaguar, which a restarted or healed replica must report `Connected` again before the next spec, and `proxies` returns the `ReplicaProxies` in front of each replica's `conn` |
| `RotationSpecs(s)`                | on `RotationFSCTopology`: stop every node, give bob a new identity certificate from his organization's CA with `RenewNodeIdentity`, and start every node again. Alice must reach bob by name and by `BobAlias`, a transaction bob endorses must commit, and the transaction committed before the rotation must still be final on both. The rotation changes the network for good, so each suite calls it in a `Describe` of its own, labelled `rotation`                                                                                |

The `crash` specs run on the main network in a target of their own,
`fabric-faultrecovery-crash` and `chaguar-faultrecovery-crash`, which the
default targets exclude, so neither target outlasts CI's per-job limit.

## Helpers

| Helper                                              | What it does                                                                                                                                                                                                                                                                                                    |
| --------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SubmitAndWaitFinal(ii, n)`                         | runs `n` two-party transactions and waits until each is final on both nodes                                                                                                                                                                                                                                     |
| `SubmitAndWaitFinalFrom`                            | the same from one of alice's replicas                                                                                                                                                                                                                                                                           |
| `WaitFinal` / `WaitFinalOn`                         | the waiting alone, on both nodes / on one node or replica                                                                                                                                                                                                                                                       |
| `Endorse` / `Order`                                 | split one transaction in two, so a spec can stop or kill a node after it has endorsed and before the transaction is ordered                                                                                                                                                                                     |
| `EndorseFrom` / `TryEndorseFrom`                    | alice collects from other responders, in turn; `TryEndorseFrom` returns the endorse view's error, so a spec can expect it to fail                                                                                                                                                                               |
| `EndorseKey`                                        | `Endorse` for a transaction that writes a value to a given key rather than to one of its own, so several transactions can write the same key                                                                                                                                                                    |
| `Broadcast`                                         | runs alice's `broadcast` view, which orders a transaction without waiting for finality, so a spec can kill alice in between                                                                                                                                                                                     |
| `TrySubmitTo`                                       | `TrySubmit` with given responders; the load spec runs workers that loop it, stops them before the kill, so each loses at most the call in flight, and restarts them once the responder endorses again                                                                                                           |
| `OrderEventually`                                   | retries `Order` while the orderers reject broadcasts, for example during a raft leader election                                                                                                                                                                                                                 |
| `EndorseEventually`                                 | retries `Endorse` while alice's connection to bob fails over to another replica                                                                                                                                                                                                                                 |
| `EndorseLiar`                                       | runs alice's `endorseLiar` view against a bob that changes the transaction before endorsing it, and returns how alice rejected the endorsement                                                                                                                                                                  |
| `Echo`                                              | runs a two-party view that touches no ledger; with `block` set, bob's responder receives the message and never replies, so a spec can kill bob mid-view                                                                                                                                                         |
| `EchoTo` / `BlockedEcho` / `BlockedEchoWithContext` | echo to a given responder; `BlockedEcho` starts a blocking echo and returns once the responder blocks on a given node or replica; `BlockedEchoWithContext` ends its call with a context the spec controls                                                                                                       |
| `EchoToLabel`                                       | echo to a responder that alice names by a label, a node name or alias, and resolves through her own endpoint service, not by the identity the platform recorded at startup                                                                                                                                      |
| `AwaitEcho`                                         | bob's responder waits for a second message that never comes, so a spec can kill alice mid-view                                                                                                                                                                                                                  |
| `MetricSum` / `MetricSumG`                          | reads a counter or gauge from a node's metrics, such as `ViewContexts` or `Sessions`, or the number of observations of a histogram; `MetricSumG` asserts through the Gomega of an `Eventually` or `Consistently` function, so poll it, not `MetricSum`                                                          |
| `StartFinality`                                     | starts a node's or replica's finality view for a transaction and returns the channel its result arrives on, so a spec can start it before the transaction is ordered                                                                                                                                            |
| `ExpectConnectionInUse`                             | waits until a connection of a node or replica holds a state on the one endpoint it uses and has given up every other, and returns that endpoint; a node's delivery reports each peer it has used as a series of its own, so `EventuallyConnectionState`, which needs every series in the state, does not fit it |
| `Query` / `ExpectSettled` / `ExpectSettledKey`      | a node's status for a transaction and the value it wrote / wait until a node reads a transaction as valid with a given value and reports it final; `ExpectSettledKey` reads the value of the key an `EndorseKey` transaction wrote                                                                              |
| `SetCommitRetries` / `SetFinalityWaitTimeout`       | Fabric suite: shorten a node's commit retry budget before the network starts / how long `IsFinal` waits for a transaction that is not final; call them in the generator of a `Describe` of its own, since they apply to every spec that shares that generator                                                   |

On Chaguar a node's vault is the committer's query service, so `Query` answers
the same on every node and does not show whether a restarted node has recovered.

Both nodes serve the `configseq` view, so a spec can change the channel
configuration with the `configupdate` helpers (`SetBatchTimeout`,
`ConfigSequenceOn`, `ExpectConfigSequence`) and check which configuration a node
holds: `integration/fabric/common/configupdate` on Fabric, and
`integration/chaguar/common/configupdate` on Chaguar, where `SetBatchTimeout`
takes the network from `NetworkOf` and a node applies a new configuration on its
config monitor's next poll of the committer.

### Postgres failover and vault rebuild

The helpers in `postgres.go` give a node's database a streaming-replication
standby (`StartStandby`, `WaitReplicated`, `KillPostgres`, `Promote`) and point
a stopped node at another `dataSource` (`DataSource`, `SetDataSource`), so a
spec can fail a node over to a new Postgres primary. `WipePostgres` empties a
stopped node's database, so the node replays the channel from the genesis block
on its next start.

A Fabric node commits a replayed transaction it has no record of only if the
transaction touches a namespace registered with the committer's
`ProcessNamespace` or another committer rule selects it. The `Module` in
[`integration/fabric/common/faultrecovery/sdk`](../../../integration/fabric/common/faultrecovery/sdk/sdk.go)
registers the faultrecovery namespace at startup. Since that also commits a
transaction whose Busy record a node lost, only the `Describe` of the wipe spec
runs on it in the Fabric suite. The Fabric endorsers suite runs its endorser
nodes on it, since a Fabric endorser processes the namespace it endorses for.
The Fabric suite's `ContractProbeModule`, which the `replication` `Describe`
runs on, adds a store with an expand and a contract step to replicas configured
with `SetContractProbeSteps(ii, replica, steps)`, so one binary stands for two
releases on a shared database.

## Partitions and latency

Killing a process makes the OS reset its connections, so the other side notices
at once. A network partition is silent. `common.Proxy.Partition()` reproduces
it: the proxy stops forwarding in both directions but closes nothing, and
`Heal()` delivers the held bytes, so every connection resumes where it stopped.
`SetLatency(d)` delays every chunk the proxy forwards by `d`.

**Fabric.** The Fabric suite's `partition` `Describe` calls `SetFaultProxies` in
its generator, which puts a proxy in front of alice's peer, bob's P2P port and
bob's database, and rewrites the `core.yaml` of both nodes to use them. FSC
reads the ordering endpoints from the channel configuration, not from
`core.yaml`, so `SetFaultProxies` also puts a proxy in front of each orderer,
lists those proxies as the `OrdererEndpoints` in `configtx.yaml` and builds the
channel genesis block again; FSC nodes and peers then reach the orderers through
them, while raft traffic stays direct.

![The proxies SetFaultProxies starts in the Fabric partition test. alice reaches
the Org1 peer for delivery and queries through a peer proxy, and opens sessions
to bob through a P2P proxy. bob reaches its Postgres through a database proxy.
FSC nodes and peers reach the orderers through orderer proxies, which the
channel configuration lists; raft between the orderers stays
direct.](../../imgs/fault-proxies.svg)

It also turns on alice's gRPC client keepalive (`KeepaliveTime`, 60 s, plus
`KeepaliveTimeout`, 10 s). nwo leaves gRPC keepalive off for every other node,
and without it a silent partition of the delivery peer is never detected. The
WebSocket between two FSC nodes has a keepalive of its own, on by default
(`fsc.p2p.opts.websocket.keepalive`, 30 s plus 10 s), which closes a silently
cut WebSocket and its sessions; `SetFaultProxies` shortens it for alice and bob
to `P2PKeepaliveInterval` plus `P2PKeepaliveTimeout`, 5 s each, so a spec sees
the cut well within a view's own receive timeout. Each spec there heals the
proxy it partitions.

**Chaguar.** The Chaguar suite's `partition` `Describe` calls its own
`SetFaultProxies`, which puts a proxy in front of the committer's notification
service and points bob's `core.yaml` at it; bob's query service stays direct,
since each query call is bounded by its own request timeout. It turns on the
keepalive of bob's notification service (`notificationService.keepalive`, see
[configuration](../../configuration.md)) with the same 60 s and 10 s: the
committer's sidecar rejects pings more often than every 60 s, and the committer
pushes nothing while no transaction is ordered, so the keepalive is what detects
a silently cut notification stream. `RewriteCore`, `RewriteReplicaCore` (the
same for one replica of a node) and `StartProxy` in
`integration/fabric/common/faultrecovery` serve both suites.

## Replicated nodes

Replicas of a node share its name, and the other nodes use only the first
resolver entry for a name, so without a load balancer every session they open
lands on replica 0. The node option `fsc.WithLoadBalancer()` starts a
round-robin TCP proxy (`common.Proxy`) in front of the P2P ports of the node's
replicas and writes the proxy's address as the node's P2P address in every other
node's `core.yaml`. The proxy forwards each new connection to the next replica
that accepts a dial and passes the bytes through, so TLS ends at the replica;
this works because nwo gives every replica of a node the same TLS key pair,
which the WebSocket transport requires since it authenticates both sides from
the TLS certificates. `FscPlatform.LoadBalancer(name).Connections()` returns the
open connections per replica P2P address, so a spec can find the replica that
holds a peer's connection; `faultrecovery.ConnectedReplica(ii, name)` returns
that replica and the others.

Alice multiplexes all her sessions to bob over one WebSocket, so the replica
that holds it serves every one of them; she reaches the other replica only after
that connection closes and she dials again. A dropped connection runs the same
close path on both ends whatever closed it. On a load balancer that closes the
connection with a FIN, alice's provider and the replica both read the end of the
stream at once, as when a replica dies; `Proxy.CloseConnections()` reproduces it
while both replicas stay up. A balancer that drops the flow silently is detected
by the WebSocket keepalive instead, as a partition is (see
[Partitions and latency](#partitions-and-latency)). `FailoverSpecs` covers the
three cases in
[#2546](https://github.com/hyperledger-labs/fabric-smart-client/issues/2546),
"fails an in-flight view cleanly when its replica dies", "continues on the other
replica when the load balancer drops the connection" and "serves new sessions
after the replica holding them dies", and a replica whose delivery lags behind,
described below.

`StopFSCNode`, `KillFSCNode` and `StartFSCNode` take a replica name such as
`bob.1` to act on that replica alone, and `Client("fsc.bob.1")` and
`WebClient("fsc.bob.1")` reach it. A node name selects the first replica in the
fault calls and the last one in `Client` and `WebClient`. Helpers that take a
node name, such as `faultrecovery.WaitFinal`, therefore reach its last replica;
while a replica is down, poll the survivor by replica ID, for example with
`WaitFinalOn(ii, "fsc.bob.0", txID)`.

The `replication` `Describe` of each faultrecovery suite runs on
`faultrecovery.ReplicatedFSCTopology`: bob with two replicas behind a load
balancer, alice with two replicas without one, each node on its own database. On
Chaguar, the finality of a transaction that is already final also comes from
the query service, so a replica shows that its own notification stream answers a
subscription only by reporting a transaction final whose finality view started
before the transaction was ordered; the Chaguar suite's
`expectStreamedFinality` does that on every bob replica.

Each replica of bob in those `Describe`s reaches its delivery through proxies of
its own: `SetReplicaDeliveryProxies` on Fabric puts one in front of each peer of
Org2 for every replica, which carries all of the replica's links to that peer,
and `SetReplicaNotificationProxies` on Chaguar one in front of the committer's
notification service, leaving the query service direct. Both return a
`ReplicaProxies`, whose `Cut` partitions the proxies of one replica and closes
the connections they forward: that replica's stream ends at once, and its
reconnects hang until `Heal`, while the other replica keeps up. `FailoverSpecs`'
"settles txs endorsed by a replica whose delivery lags behind" cuts the replica
holding alice's connection. The replica endorses a transaction, and the spec
starts the replica's finality view for it before alice orders it; only the other
replica's delivery sees the block, and the finality view still returns within
`LaggingSettleTimeout` while the replica is cut, since the replica learns the
transaction is final from the state the replicas share, the vault on Fabric and
the committer's query service on Chaguar
([#2547](https://github.com/hyperledger-labs/fabric-smart-client/issues/2547)).
The spec watches that finality view rather than bob's responder: the responder
runs in the context of alice's session, which ends right after bob endorses, so
its own wait for finality is cancelled.

The Fabric suite's "keeps a key's latest value when a replica commits a block
late" cuts the same replica
([#2545](https://github.com/hyperledger-labs/fabric-smart-client/issues/2545)).
The cut replica endorses a transaction `x` on one key and reads it as Busy, and
only the other replica commits it. Alice then closes her connection until the
load balancer hands her the other replica, which endorses and commits a later
transaction `y` on the same key, so the cut replica never reads `y`'s status. A
replica that saw `y` as Busy would commit `y` again after `x` and so put the key
right again. A replica of bob has to endorse `y` at all, since the SDK of this
suite makes bob commit only the transactions he endorsed. After the heal, the
cut replica commits the blocks of `x` and `y`, and must skip `x`, which the
shared vault holds as Valid. The spec waits on the replica's `block_commit`
histogram until it has committed `x`'s block, then expects the key to hold
`y`'s value on both replicas. A later transaction on the key would not show a
key set back: alice, the initiator, reads the key from her own vault when she
builds the read-write set, and the other replica's commit of that transaction
would overwrite the stale value.

## Connection state

`fsc.Connection` holds the four labels of a series: `Network`, `Channel`,
`Component` and `Endpoint`. An empty field matches any value, and at least one
series must match. Leaving `Network` or `Channel` empty therefore requires the
connections of every network or channel to be in `want`, so one that is down
cannot hide behind another:

```go
ii.EventuallyConnectionState("alice", fsc.Connection{Component: "delivery"}, connstate.Connected, time.Minute)
```

The gauge holds what the node last observed, which can be stale. The `orderer`
series changes only when the node broadcasts: after `StopOrderer` it keeps its
pre-stop value until a broadcast fails, so asserting `Connected` right after the
stop passes while the orderer is down. Make the node broadcast before asserting
a state that follows an orderer fault. The states, the component names and when
each component reports are listed under
[Connection State](../../platform/view/services/monitoring_metrics.md#connection-state).
