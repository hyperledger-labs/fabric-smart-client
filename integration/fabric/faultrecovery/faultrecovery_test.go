/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package faultrecovery_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/configupdate"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery"
	fsdk "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery/views"
	cviews "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	fabricfaultrecovery "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/faultrecovery"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	fabricdelivery "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

const (
	dbPrefix = "fr"

	commitRetries  = "fsc_fabric_committer_commit_retries"
	commitFailures = "fsc_fabric_committer_commit_failures"
	// blockCommits is a histogram, so faultrecovery.MetricSum returns the number of blocks
	// a node's committer has committed.
	blockCommits = "fsc_fabric_committer_block_commit"

	// postgresOutage labels the long Postgres outage specs, which run in a target of
	// their own.
	postgresOutage = "postgres-outage"
	// replication labels the specs on replicated nodes, which run in a target of their own.
	replication = "replication"
	// partition labels the specs that cut links silently through fault proxies, which run
	// in a target of their own.
	partition = "partition"
	// bft labels the specs on SmartBFT orderers, which run in a target of their own.
	bft = "bft"
	// rotation labels the spec that rotates a node's identity, which changes the network for
	// good and runs in a target of its own.
	rotation = "rotation"
)

var (
	delivery = fsc.Connection{Component: fabricdelivery.ComponentDelivery}
	database = fsc.Connection{Component: connstate.ComponentDatabase}

	// bobReplicas are the replica IDs of bob in faultrecovery.ReplicatedFSCTopology.
	bobReplicas = []string{"fsc.bob.0", "fsc.bob.1"}
)

func newInfrastructure() (*integration.Infrastructure, error) {
	return newInfrastructureWith()
}

func newInfrastructureWith(extra ...driver.Module) (*integration.Infrastructure, error) {
	return integration.Generate(
		integration.FabricFaultRecoveryPort.StartPortForNode(),
		integration.WithRaceDetection,
		fabricfaultrecovery.Topology(dbPrefix, extra...)...,
	)
}

// The specs share one network: each must leave it healthy, see faultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Fabric", Ordered, ContinueOnFailure, Label(fsc.WebSocket), func() {
	s := integration.NewTestSuite(newInfrastructure)
	faultrecovery.ShareNetwork(s)

	It("commits a transaction on a healthy network", func() {
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("reads a committed transaction back through the ledger API", func() {
		txID := faultrecovery.SubmitAndWaitFinal(s.II, 1)[0]
		unknownTxID := "unknown-" + txID
		res := faultrecovery.LedgerOf(s.II, "alice", txID, unknownTxID)
		Expect(res.ValidationCode).To(Equal(int32(peer.TxValidationCode_VALID)))
		Expect(res.BlockHasTx).To(BeTrue())
		Expect(res.LedgerHeight).To(BeNumerically(">", res.BlockNumber))
		// Callers such as Panurus tell a missing transaction apart by this message.
		Expect(res.UnknownTxErr).To(ContainSubstring("no such transaction ID [" + unknownTxID + "]"))
	})

	faultrecovery.CrashSpecs(s, "bob")
	faultrecovery.CrashSpecs(s, "charlie")
	faultrecovery.ClientSpecs(s)
	faultrecovery.ViewSpecs(s)
	faultrecovery.DependencySpecs(s, dbPrefix)
	faultrecovery.HostileSpecs(s)

	It("applies a config update made while down", func() {
		original := configupdate.BatchTimeout(s.II)
		before := configupdate.ConfigSequenceOn(Default, s.II, "bob")

		// Bob endorses the tx, then misses the config block and the later block that
		// commits the tx. A small BatchTimeout change keeps this spec fast.
		tx := faultrecovery.Endorse(s.II, 1)
		s.II.StopFSCNode("bob")
		configupdate.SetBatchTimeout(s.II, original+500*time.Millisecond)
		faultrecovery.Order(s.II, tx)
		s.II.StartFSCNode("bob")

		// Bob receives the config block from delivery, then commits the block after it.
		// The sequence moves once the membership service is updated, before ordering is
		// reconfigured; a failed reconfiguration makes bob retry the config block, which
		// holds back the tx's block, so WaitFinal on bob catches it.
		configupdate.ExpectConfigSequence(s.II, before+1, "bob", "alice")
		faultrecovery.WaitFinal(s.II, tx.TxID)
		// A new tx needs bob to endorse it on the new configuration.
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))

		// Leave the shared network's BatchTimeout as this spec found it.
		configupdate.SetBatchTimeout(s.II, original)
		configupdate.ExpectConfigSequence(s.II, before+2, "alice", "bob")
	})

	It("survives delivery peer restart", func() {
		// Endorsing needs bob's peers for service discovery, so the tx is endorsed first.
		// An FSC node is configured with the peers of its own organization, so with both of
		// Org2's peers down bob's delivery can only wait.
		tx := faultrecovery.Endorse(s.II, 1)
		for _, p := range fabricfaultrecovery.Org2Peers {
			s.II.StopPeer(p)
		}
		expectDelivery(s.II, "bob", connstate.Reconnecting, time.Minute)

		// Alice orders through the orderers and learns finality from Org1's peer, so only
		// bob misses the block.
		faultrecovery.Order(s.II, tx)
		for _, p := range fabricfaultrecovery.Org2Peers {
			s.II.StartPeer(p)
		}

		faultrecovery.WaitFinal(s.II, tx.TxID)
		expectDelivery(s.II, "bob", connstate.Connected, faultrecovery.RecoveryTimeout)
		// A full transaction proves that bob's peers endorse again before the next spec runs.
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("fails over delivery to the other peer", func() {
		n := fabric.Network(s.II.NWOCtx, "default").Network
		addresses := map[string]string{}
		for _, p := range fabricfaultrecovery.Org2Peers {
			addresses[p] = n.PeerAddress(n.PeerByName(p), network.ListenPort)
		}

		used := expectDelivery(s.II, "bob", connstate.Connected, time.Minute)
		var stopped, other string
		for p, a := range addresses {
			if a == used {
				stopped = p
			} else {
				other = p
			}
		}
		Expect(stopped).NotTo(BeEmpty(), "bob's delivery uses [%s], no peer of Org2", used)
		s.II.StopPeer(stopped)
		DeferCleanup(s.II.StartPeer, stopped)

		Expect(expectDelivery(s.II, "bob", connstate.Connected, faultrecovery.RecoveryTimeout)).To(Equal(addresses[other]))
		// Bob's discovery picks from the same peers but skips the stopped one only while
		// delivery's failure report on it cools down, so the transactions run right after
		// the failover.
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 2)).To(HaveLen(2))
	})

	It("broadcasts via remaining orderers", func() {
		// Which orderer leads raft is not known, so the stopped one may be the leader:
		// OrderEventually rides out the election that follows.
		stopped := fabricfaultrecovery.Orderers[0]
		s.II.StopOrderer(stopped)
		tx := faultrecovery.Endorse(s.II, 1)
		faultrecovery.OrderEventually(s.II, tx)
		faultrecovery.WaitFinal(s.II, tx.TxID)

		for _, o := range fabricfaultrecovery.Orderers {
			if o != stopped {
				s.II.StopOrderer(o)
			}
		}
		for _, o := range fabricfaultrecovery.Orderers {
			s.II.StartOrderer(o)
		}
		tx = faultrecovery.Endorse(s.II, 2)
		faultrecovery.OrderEventually(s.II, tx)
		faultrecovery.WaitFinal(s.II, tx.TxID)
	})
})

// Its own Describe, so the namespace registration that lets a wiped node rebuild does
// not apply to the specs above, where it would let bob commit a tx whose Busy record
// was lost.
var _ = Describe("Fault Recovery with Fabric on a node that rebuilds its vault", Ordered, ContinueOnFailure, Label(fsc.WebSocket), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return newInfrastructureWith(&fsdk.Module{})
	})
	faultrecovery.ShareNetwork(s)

	It("rebuilds a node whose vault was wiped", func() {
		txIDs := faultrecovery.SubmitAndWaitFinal(s.II, 10)
		s.II.StopFSCNode("bob")
		faultrecovery.WipePostgres(faultrecovery.DBName(dbPrefix, "bob"))
		s.II.StartFSCNode("bob")

		// Bob replays the channel from the genesis block and commits these txs again
		// because their namespace is registered, see fsdk.Module. The
		// replay takes about a second, well within RecoveryTimeout.
		for i, txID := range txIDs {
			Eventually(func(g Gomega) {
				res, err := faultrecovery.Query(s.II, "bob", txID)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(res).To(Equal(&views.QueryResult{Status: fdriver.Valid, Value: i}))
			}, faultrecovery.RecoveryTimeout, time.Second).Should(Succeed(), "tx %d [%s] not rebuilt on bob", i, txID)
		}
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})
})

// Bob's two replicas sit behind a load balancer; alice has two replicas without one. The
// specs share one network and must leave every replica running, see
// faultrecovery.ShareNetwork. The nodes run fabricfaultrecovery.ContractProbeModule, which
// adds a store only to replicas configured for it. Each replica of bob reaches its peers
// through proxies of its own, so a spec can cut the delivery of one replica.
var _ = Describe("Fault Recovery with Fabric and replicas", Ordered, ContinueOnFailure, Label(fsc.WebSocket, replication), func() {
	var deliveryProxies faultrecovery.ReplicaProxies
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.Generate(
			integration.FabricFaultRecoveryPort.StartPortForNode(),
			integration.WithRaceDetection,
			fabricfaultrecovery.ReplicatedTopology(dbPrefix, fabricfaultrecovery.ContractProbeModule{})...,
		)
		if err != nil {
			return nil, err
		}
		deliveryProxies.Close()
		deliveryProxies = fabricfaultrecovery.SetReplicaDeliveryProxies(ii)
		return ii, nil
	})
	faultrecovery.ShareNetwork(s)
	AfterAll(func() { deliveryProxies.Close() })

	It("commits through the load balancer", func() {
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 10)).To(HaveLen(10))
		// Alice multiplexes her sessions to bob over one connection, held by one replica.
		Expect(s.II.FscPlatform.LoadBalancer("bob").Connections()).To(HaveLen(1))
	})

	It("settles a tx on the surviving replica", func() {
		// The bob replica holding alice's connection endorses the tx and stores it in the
		// shared vault.
		tx := faultrecovery.Endorse(s.II, 1)
		endorser, others := faultrecovery.ConnectedReplica(s.II, "bob")
		s.II.KillFSCNode(endorser.UniqueName)
		faultrecovery.Order(s.II, tx)

		for _, r := range others {
			faultrecovery.ExpectSettled(s.II, r.ID(), tx.TxID, 1)
		}
		s.II.StartFSCNode(endorser.UniqueName)
		faultrecovery.ExpectSettled(s.II, endorser.ID(), tx.TxID, 1)
	})

	faultrecovery.FailoverSpecs(s, delivery, func() faultrecovery.ReplicaProxies { return deliveryProxies })

	// Guards #2545: a replica whose delivery lags behind commits a block after the other
	// replica committed it and a later block that writes the same key, and must not set the
	// key back. The lagging replica reads the first tx as Busy and never reads the later one:
	// a replica that saw the later tx as Busy would commit it again too, and so put the key
	// right again.
	It("keeps a key's latest value when a replica commits a block late", func() {
		const key = "late-commit"
		// The first tx opens alice's connection, which ConnectedReplica looks for.
		created := faultrecovery.Order(s.II, faultrecovery.EndorseKey(s.II, key, 0))
		held, others := faultrecovery.ConnectedReplica(s.II, "bob")
		Expect(others).To(HaveLen(1))
		other := others[0]
		faultrecovery.ExpectSettledKey(s.II, other.ID(), created, key, 0)

		DeferCleanup(deliveryProxies.Heal, held.UniqueName)
		deliveryProxies.Cut(held.UniqueName)
		faultrecovery.ExpectConnectionInUse(s.II, held.ID(), delivery, connstate.Reconnecting, time.Minute)
		blocks := faultrecovery.MetricSum(s.II, held.ID(), blockCommits)

		// held endorses x and reads it as Busy, then only the other replica commits it.
		x := faultrecovery.EndorseKey(s.II, key, 1)
		res, err := faultrecovery.Query(s.II, held.ID(), x.TxID)
		Expect(err).NotTo(HaveOccurred())
		Expect(res.Status).To(Equal(fdriver.Busy))
		faultrecovery.Order(s.II, x)
		faultrecovery.ExpectSettledKey(s.II, other.ID(), x.TxID, key, 1)

		// The other replica endorses and commits y, so held never reads y's status. A replica
		// of bob has to endorse y: the suite's module makes bob commit only the txs he endorsed.
		Eventually(func(g Gomega) {
			lb := s.II.FscPlatform.LoadBalancer("bob")
			lb.CloseConnections()
			g.Expect(faultrecovery.Echo(s.II, false)).To(Succeed())
			g.Expect(lb.Connections()).To(SatisfyAll(
				HaveLen(1),
				HaveKey(s.II.FscPlatform.PeerAddress(other, fsc.P2PPort)),
			))
		}, time.Minute, time.Second).Should(Succeed(), "alice's connection never reached [%s]", other.UniqueName)
		y := faultrecovery.Order(s.II, faultrecovery.EndorseKey(s.II, key, 2))
		faultrecovery.ExpectSettledKey(s.II, other.ID(), y, key, 2)

		// held catches up and must skip x, which the shared vault holds as Valid. After the cut
		// it commits at least the block its stream restarts at, x's and y's, in that order, so
		// its third commit after the cut is x's or a later one.
		deliveryProxies.Heal(held.UniqueName)
		faultrecovery.ExpectConnectionInUse(s.II, held.ID(), delivery, connstate.Connected, time.Minute)
		Eventually(func(g Gomega) float64 {
			return faultrecovery.MetricSumG(g, s.II, held.ID(), blockCommits)
		}, faultrecovery.RecoveryTimeout, time.Second).Should(BeNumerically(">=", blocks+3))
		for _, r := range []string{held.ID(), other.ID()} {
			faultrecovery.ExpectSettledKey(s.II, r, y, key, 2)
		}
	})

	// Both replicas migrate the shared database at once; the migration lock lets one run
	// each step while the other waits (TestPostgresMigrate covers that each step runs once).
	// The endorse-tx store and the vault require their contract step, which a v0.26 database
	// has pending, so both replicas run node migrate --contract, as an upgrade from v0.26 does.
	It("migrates a v0.26 database from both replicas at once", func() {
		db := faultrecovery.DBName(dbPrefix, "bob")
		for _, r := range []string{"bob.0", "bob.1"} {
			s.II.StopFSCNode(r)
		}
		// Turn bob's database into the v0.26 layout: no versions table, and the KVS and every
		// vault state table keyed (pkey, ns). Step 1 of those stores reorders the key.
		faultrecovery.Psql(db, "DROP TABLE fsc_schema_versions")
		tables := strings.Fields(faultrecovery.Psql(db, "SELECT string_agg(tablename, ' ') FROM pg_tables WHERE schemaname = 'public' AND (tablename = 'fsc_kvs' OR tablename LIKE '%_vstate')"))
		Expect(tables).To(ContainElement("fsc_kvs"))
		Expect(len(tables)).To(BeNumerically(">=", 2), "bob has a vault state table")
		for _, t := range tables {
			pk := faultrecovery.Psql(db, "SELECT conname FROM pg_constraint WHERE conrelid = '"+t+"'::regclass AND contype = 'p'")
			faultrecovery.Psql(db, "ALTER TABLE "+t+" DROP CONSTRAINT "+pk+", ADD PRIMARY KEY (pkey, ns)")
		}

		var wg sync.WaitGroup
		for _, r := range []string{"bob.0", "bob.1"} {
			wg.Go(func() {
				defer GinkgoRecover()
				session := s.II.MigrateFSCNode(r, "--contract")
				Expect(session.ExitCode()).To(BeZero(), string(session.Err.Contents()))
			})
		}
		wg.Wait()
		for _, r := range []string{"bob.0", "bob.1"} {
			s.II.StartFSCNode(r)
		}

		// Both replicas started, so every store reached its latest step, and the key of every
		// reordered table is (ns, pkey) again.
		for _, t := range tables {
			Expect(faultrecovery.Psql(db, "SELECT count(*) FROM fsc_schema_versions WHERE store = '"+t+"'")).To(Equal("1"), t)
			Expect(faultrecovery.Psql(db, "SELECT string_agg(a.attname, ',' ORDER BY k.ord) FROM pg_constraint c CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum WHERE c.conrelid = '"+t+"'::regclass AND c.contype = 'p'")).To(Equal("ns,pkey"), t)
		}
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	// Bob's replicas share the FSC id "bob", so the opener row of the previous release
	// stays after both are upgraded and only --forget-opener lets the contract step run.
	It("runs a contract step once no replica runs the previous release", func() {
		db := faultrecovery.DBName(dbPrefix, "bob")
		probe := fabricfaultrecovery.ContractProbeTable
		stopBob := func() {
			for _, r := range []string{"bob.0", "bob.1"} {
				s.II.StopFSCNode(r)
			}
		}
		expectExit := func(code int, replica string, flags ...string) string {
			session := s.II.MigrateFSCNode(replica, flags...)
			out := string(session.Out.Contents()) + string(session.Err.Contents())
			ExpectWithOffset(1, session.ExitCode()).To(Equal(code), out)
			return out
		}

		// bob.0 runs the previous release (step 1), bob.1 the next (steps 2 and 3); bob.1
		// runs the expand step and holds back the contract step, and bob.0 still opens the
		// store.
		stopBob()
		fabricfaultrecovery.SetContractProbeSteps(s.II, "bob.0", 1)
		fabricfaultrecovery.SetContractProbeSteps(s.II, "bob.1", 3)
		s.II.StartFSCNode("bob.0")
		s.II.StartFSCNode("bob.1")
		Expect(faultrecovery.Psql(db, "SELECT version || ',' || readable_by FROM fsc_schema_versions WHERE store = '"+probe+"'")).To(Equal("2,0"))
		// The previous release still opens the store after the expand step.
		s.II.StopFSCNode("bob.0")
		s.II.StartFSCNode("bob.0")
		// The previous release writes the old form.
		faultrecovery.Psql(db, "INSERT INTO "+probe+" (id, old_v) VALUES (1, 10)")

		// --contract refuses while bob.0 runs the previous release, and names the node.
		s.II.StopFSCNode("bob.1")
		out := expectExit(cli.ExitOlderOpener, "bob.1", "--contract")
		Expect(out).To(ContainSubstring("node [bob] knows step 1"))

		// bob.0 is upgraded; its old row stays, so the step is still refused.
		s.II.StopFSCNode("bob.0")
		fabricfaultrecovery.SetContractProbeSteps(s.II, "bob.0", 3)
		s.II.StartFSCNode("bob.0")
		expectExit(cli.ExitOlderOpener, "bob.1", "--contract")

		// With no replica on the previous release, forgetting bob runs it; the backfill
		// keeps the row written in the old form.
		s.II.StopFSCNode("bob.0")
		expectExit(0, "bob.1", "--contract", "--forget-opener", "bob")
		Expect(faultrecovery.Psql(db, "SELECT version || ',' || readable_by FROM fsc_schema_versions WHERE store = '"+probe+"'")).To(Equal("3,3"))
		Expect(faultrecovery.Psql(db, "SELECT new_v FROM "+probe+" WHERE id = 1")).To(Equal("10"))

		// A rollback to the previous release now refuses the store instead of misreading it.
		fabricfaultrecovery.SetContractProbeSteps(s.II, "bob.0", 1)
		expectExit(cli.ExitSchemaTooNew, "bob.0", "--check")

		// Later specs, such as one that drops the versions table, run without the probe.
		for _, r := range []string{"bob.0", "bob.1"} {
			fabricfaultrecovery.SetContractProbeSteps(s.II, r, 0)
			s.II.StartFSCNode(r)
		}
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("keeps committing when one replica is killed", func() {
		// Both replicas commit every block to the shared vault. The killed replica holds no
		// session from alice, so it dies as a committer and no tx may fail. The first tx
		// opens alice's connection, which ConnectedReplica looks for.
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
		held, others := faultrecovery.ConnectedReplica(s.II, "bob")
		Expect(others).To(HaveLen(1))
		idle := others[0]
		var txIDs []string
		for i := range 10 {
			if i == 3 {
				s.II.KillFSCNode(idle.UniqueName)
			}
			txIDs = append(txIDs, faultrecovery.Order(s.II, faultrecovery.Endorse(s.II, i)))
		}
		// Not faultrecovery.WaitFinal: it asks Client("bob"), which may be the dead replica.
		for i, txID := range txIDs {
			faultrecovery.ExpectSettled(s.II, held.ID(), txID, i)
		}

		// The replicas share one vault, so the Query shows that the restarted replica
		// serves views again; its connected delivery shows that it commits again.
		s.II.StartFSCNode(idle.UniqueName)
		last := len(txIDs) - 1
		faultrecovery.ExpectSettled(s.II, idle.ID(), txIDs[last], last)
		for _, r := range []string{held.ID(), idle.ID()} {
			s.II.EventuallyConnectionState(r, delivery, connstate.Connected, time.Minute)
		}
	})

	faultrecovery.RollingRestartSpecs(s, delivery)

	// Guards #2253: each replica holds its own membership service, so each must apply a
	// config block, also one that another replica already recorded in the shared vault.
	It("applies a config update another replica recorded", func() {
		replicas := []string{"fsc.alice.0", "fsc.alice.1", "fsc.bob.0", "fsc.bob.1"}
		original := configupdate.BatchTimeout(s.II)
		before := configupdate.ConfigSequenceOn(Default, s.II, replicas[0])

		// Live replicas receive the config block at about the same time and both apply
		// it, so alice.1 is frozen until alice.0 has recorded it. No view runs on alice
		// meanwhile, so the pause blocks nothing else.
		s.II.PauseFSCNode("alice.1")
		DeferCleanup(s.II.ResumeFSCNode, "alice.1")
		configupdate.SetBatchTimeout(s.II, original+500*time.Millisecond)
		configupdate.ExpectConfigSequence(s.II, before+1, "fsc.alice.0")
		s.II.ResumeFSCNode("alice.1")
		configupdate.ExpectConfigSequence(s.II, before+1, replicas...)
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))

		// Leave the shared network's BatchTimeout as this spec found it.
		configupdate.SetBatchTimeout(s.II, original)
		configupdate.ExpectConfigSequence(s.II, before+2, replicas...)
	})

	It("closes the responder session when an initiator replica dies", func() {
		// Either bob replica may hold alice.1's session, so the gauges are summed over both.
		Eventually(func(g Gomega) float64 {
			return bobSum(g, s.II, faultrecovery.ViewContexts)
		}, time.Minute, time.Second).Should(BeZero())
		// A session left over from an earlier spec closes on its own sessionStreamGrace (5 s)
		// after its stream died, so the baseline is a count that holds for 10 s.
		var sessions float64
		Eventually(func(g Gomega) {
			sessions = bobSum(g, s.II, faultrecovery.Sessions)
			g.Consistently(func(g Gomega) float64 {
				return bobSum(g, s.II, faultrecovery.Sessions)
			}, 10*time.Second, time.Second).Should(Equal(sessions))
		}, time.Minute, time.Second).Should(Succeed())

		echo := make(chan error, 1)
		go func() {
			defer GinkgoRecover()
			echo <- faultrecovery.AwaitEcho(s.II, s.II.Client("fsc.alice.1"))
		}()
		Eventually(func(g Gomega) float64 {
			return bobSum(g, s.II, faultrecovery.ViewContexts)
		}, time.Minute, 100*time.Millisecond).Should(BeNumerically(">", 0))
		// Bob registers the responder session before it creates the responder's context.
		Expect(bobSum(Default, s.II, faultrecovery.Sessions)).To(Equal(sessions + 1))
		s.II.KillFSCNode("alice.1")
		DeferCleanup(s.II.StartFSCNode, "alice.1")
		Eventually(echo, time.Minute).Should(Receive(HaveOccurred()))

		Eventually(func(g Gomega) {
			g.Expect(bobSum(g, s.II, faultrecovery.ViewContexts)).To(BeZero())
			g.Expect(bobSum(g, s.II, faultrecovery.Sessions)).To(Equal(sessions))
		}, faultrecovery.SessionCloseTimeout, time.Second).Should(Succeed())
		Expect(faultrecovery.SubmitAndWaitFinalFrom(s.II, "fsc.alice.0", 1)).To(HaveLen(1))
	})

	It("resumes commits on every replica after Postgres restart", func() {
		db := faultrecovery.DBName(dbPrefix, "bob")
		// The outage stays below the default commit retry budget of about a minute (5
		// retries, 10 s apart), and a lost connection does not use up the budget anyway.
		const outage = 20 * time.Second

		before := faultrecovery.SubmitAndWaitFinal(s.II, 3)
		// Endorsing writes to bob's database, so these txs are endorsed before the outage
		// and ordered during it, and both replicas retry their blocks against it.
		txs := make([]*views.Endorsed, 3)
		for i := range txs {
			txs[i] = faultrecovery.Endorse(s.II, i)
		}
		retries, failures := map[string]float64{}, map[string]float64{}
		for _, r := range bobReplicas {
			retries[r] = faultrecovery.MetricSum(s.II, r, commitRetries)
			failures[r] = faultrecovery.MetricSum(s.II, r, commitFailures)
		}
		expectHealthyCommits(s.II, failures)

		stopped := time.Now()
		s.II.StopPostgres(db)
		for _, r := range bobReplicas {
			s.II.EventuallyConnectionState(r, database, connstate.Reconnecting, time.Minute)
		}
		during := make([]string, len(txs))
		for i, tx := range txs {
			during[i] = faultrecovery.Order(s.II, tx)
		}
		for _, r := range bobReplicas {
			Eventually(func(g Gomega) float64 {
				return faultrecovery.MetricSumG(g, s.II, r, commitRetries)
			}, time.Minute, time.Second).Should(BeNumerically(">", retries[r]), "commit retries on [%s]", r)
		}
		// The sleep is the rest of the outage: nothing signals that it has lasted long enough.
		time.Sleep(time.Until(stopped.Add(outage)))

		s.II.StartPostgres(db)
		for _, r := range bobReplicas {
			s.II.EventuallyConnectionState(r, database, connstate.Connected, time.Minute)
		}
		after := faultrecovery.SubmitAndWaitFinal(s.II, 3)

		for _, r := range bobReplicas {
			for _, txIDs := range [][]string{before, during, after} {
				for i, txID := range txIDs {
					faultrecovery.ExpectSettled(s.II, r, txID, i)
				}
			}
		}
		// A stopped delivery stays stopped and the failure counter only grows, so a check
		// after the outage also catches a failure during it.
		expectHealthyCommits(s.II, failures)
	})
})

// expectHealthyCommits checks that no replica of bob has stopped its delivery or recorded
// a commit failure beyond failures, its count per replica ID.
func expectHealthyCommits(ii *integration.Infrastructure, failures map[string]float64) {
	for _, r := range bobReplicas {
		ExpectWithOffset(1, faultrecovery.MetricSum(ii, r, commitFailures)).To(Equal(failures[r]), "commit failures on [%s]", r)
		families, err := ii.WebClient(r).Metrics()
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		ExpectWithOffset(1, fsc.ParseConnectionState(families, delivery)).NotTo(ContainElement(connstate.Stopped), "delivery on [%s]", r)
	}
}

// bobSum returns the sum of the counter or gauge name over bob's replicas, asserting
// each scrape through g.
func bobSum(g Gomega, ii *integration.Infrastructure, name string) float64 {
	var sum float64
	for _, r := range bobReplicas {
		sum += faultrecovery.MetricSumG(g, ii, r, name)
	}
	return sum
}

// expectDelivery waits until the delivery of node holds want on one peer and has given up
// every other peer it used, and returns that peer's address; see
// faultrecovery.ExpectConnectionInUse.
func expectDelivery(ii *integration.Infrastructure, node string, want connstate.State, timeout time.Duration) string {
	return faultrecovery.ExpectConnectionInUse(ii, node, delivery, want, timeout)
}

// Its own Describe, so the shortened commit retry budget applies to these specs only. The
// specs share one network, see faultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Fabric during a long Postgres outage", Ordered, ContinueOnFailure, Label(fsc.WebSocket, postgresOutage), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := newInfrastructure()
		if err != nil {
			return nil, err
		}
		// A one-second commit retry budget, so a Postgres outage of a few seconds
		// already outlasts it.
		fabricfaultrecovery.SetCommitRetries(ii, "bob", 1, time.Second)
		// IsFinal on bob gives up on a tx that is not final after 15 s instead of the 300 s
		// default, so a spec sees the error for a tx that is never ordered. It also bounds
		// bob's responder, which then stops waiting for a tx delayed by an outage before
		// the tx commits; no spec here asserts on the responder.
		fabricfaultrecovery.SetFinalityWaitTimeout(ii, "bob", 15*time.Second)
		return ii, nil
	})
	faultrecovery.ShareNetwork(s)

	It("resumes commits after Postgres restart", func() {
		db := faultrecovery.DBName(dbPrefix, "bob")

		// Endorsing writes to bob's database, so the txs are endorsed before the outage
		// and ordered during it.
		txs := make([]*views.Endorsed, 5)
		for i := range txs {
			txs[i] = faultrecovery.Endorse(s.II, i)
		}
		retries := faultrecovery.MetricSum(s.II, "bob", commitRetries)
		failures := faultrecovery.MetricSum(s.II, "bob", commitFailures)

		s.II.StopPostgres(db)
		s.II.EventuallyConnectionState("bob", database, connstate.Reconnecting, time.Minute)
		for _, tx := range txs {
			faultrecovery.Order(s.II, tx)
		}

		// Bob keeps retrying its block past the one-second budget instead of stopping
		// delivery.
		Eventually(func(g Gomega) float64 {
			return faultrecovery.MetricSumG(g, s.II, "bob", commitRetries)
		}, time.Minute, time.Second).Should(BeNumerically(">", retries+1))
		Consistently(func(g Gomega) {
			g.Expect(faultrecovery.MetricSumG(g, s.II, "bob", commitFailures)).To(Equal(failures))
			families, err := s.II.WebClient("bob").Metrics()
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(fsc.ParseConnectionState(families, delivery)).To(HaveEach(connstate.Connected))
		}, 10*time.Second, time.Second).Should(Succeed())

		s.II.StartPostgres(db)
		// While the database is down the committer backs off for up to a minute between
		// attempts, so the first commit after the restart can take that long.
		for _, tx := range txs {
			faultrecovery.WaitFinal(s.II, tx.TxID)
		}
		s.II.EventuallyConnectionState("bob", database, connstate.Connected, time.Minute)
		Expect(faultrecovery.MetricSum(s.II, "bob", commitFailures)).To(Equal(failures))
	})

	It("migrates a node that skips table creation", func() {
		db := faultrecovery.DBName(dbPrefix, "bob")
		s.II.StopFSCNode("bob")
		// Without its version rows every store of bob has step 1 pending.
		faultrecovery.Psql(db, "DROP TABLE fsc_schema_versions")
		faultrecovery.SetSkipCreateTable(s.II, "bob", true)
		DeferCleanup(faultrecovery.SetSkipCreateTable, s.II, "bob", false)

		// --check lists every store with pending steps, not only the first, and exits 10.
		// The endorse-tx store and the vault also have a contract step, which --check
		// without --contract holds back, so only step 1 is pending for them too.
		check := s.II.MigrateFSCNode("bob", "--check")
		Expect(check.ExitCode()).To(Equal(cli.ExitPending))
		out := string(check.Err.Contents()) + string(check.Out.Contents())
		for store, latest := range map[string]int{
			"fsc_kvs": 1, "fsc_default_bind": 1, "fsc_default_sign": 1, "fsc_default_aud": 1,
			"fsc_default_etx": 4, "fsc_default_meta": 1, "fsc_default_env": 1, "fsc_default__testchannel_vstate": 2,
		} {
			want := fmt.Sprintf("store [%s] is at version 0, binary expects %d; pending: step 1 [", store, latest)
			Expect(strings.Contains(out, want)).To(BeTrue(), "store [%s] not listed as pending", store)
		}

		// Without --contract the endorse-tx store and the vault stop before the contract step
		// they require, so the run fails and names --contract, which then runs it.
		migrated := s.II.MigrateFSCNode("bob")
		Expect(migrated.ExitCode()).To(Equal(cli.ExitPending))
		Expect(string(migrated.Err.Contents()) + string(migrated.Out.Contents())).To(ContainSubstring("store [fsc_default_etx]: step 3 [platforms by their current names]: required contract step has not run; run node migrate --contract"))
		Expect(s.II.MigrateFSCNode("bob", "--contract").ExitCode()).To(BeZero())
		// --check passes only when every store is at its latest step.
		Expect(s.II.MigrateFSCNode("bob", "--check").ExitCode()).To(BeZero())
		// Every open records bob in the openers table.
		Expect(faultrecovery.Psql(db, "SELECT DISTINCT node FROM fsc_schema_openers")).To(ContainSubstring("bob"))

		s.II.StartFSCNode("bob")
		faultrecovery.SubmitAndWaitFinal(s.II, 1)
	})

	It("reports a never-ordered tx as busy after a restart", func() {
		// Bob endorses the tx and holds it as Busy; alice never orders it.
		tx := faultrecovery.Endorse(s.II, 1)
		s.II.KillFSCNode("bob")
		s.II.StartFSCNode("bob")

		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, err := s.II.Client("bob").CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: tx.TxID}))
		Expect(err).To(MatchError(ContainSubstring(fdriver.ErrFinalityTimeout.Error())))
		Expect(err).To(MatchError(ContainSubstring("last known status [busy]")))

		// The stuck tx blocks nothing.
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	// Must stay the last spec: it kills bob's primary and points bob at the standby for good.
	It("fails over to a promoted Postgres standby", func() {
		db := faultrecovery.DataSource(s.II, "bob")
		primary, standby := db.Container, db.Container+"-standby"
		standbyPort := faultrecovery.StartStandby(primary, standby)

		// Bob lists both hosts and accepts only the one that takes writes.
		s.II.StopFSCNode("bob")
		faultrecovery.SetDataSource(s.II, "bob", "postgres://"+db.User+":"+db.Pass+"@127.0.0.1:"+db.Port+",127.0.0.1:"+standbyPort+
			"/"+db.DBName+"?target_session_attrs=read-write&connect_timeout=5&sslmode=disable")
		s.II.StartFSCNode("bob")

		// Endorsing writes to bob's database, so the txs are endorsed before the outage
		// and ordered during it.
		txs := make([]*views.Endorsed, 3)
		for i := range txs {
			txs[i] = faultrecovery.Endorse(s.II, i)
		}
		faultrecovery.WaitReplicated(primary, standby)
		retries := faultrecovery.MetricSum(s.II, "bob", commitRetries)
		failures := faultrecovery.MetricSum(s.II, "bob", commitFailures)

		faultrecovery.KillPostgres(primary)
		s.II.EventuallyConnectionState("bob", database, connstate.Reconnecting, time.Minute)
		for _, tx := range txs {
			faultrecovery.Order(s.II, tx)
		}

		// Bob keeps retrying its block past the one-second budget while no host
		// accepts writes.
		Eventually(func(g Gomega) float64 {
			return faultrecovery.MetricSumG(g, s.II, "bob", commitRetries)
		}, time.Minute, time.Second).Should(BeNumerically(">", retries+1))
		Consistently(func(g Gomega) float64 {
			return faultrecovery.MetricSumG(g, s.II, "bob", commitFailures)
		}, 10*time.Second, time.Second).Should(Equal(failures))

		faultrecovery.Promote(standby)
		for i, tx := range txs {
			Eventually(func(g Gomega) {
				res, err := faultrecovery.Query(s.II, "bob", tx.TxID)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(res).To(Equal(&views.QueryResult{Status: fdriver.Valid, Value: i}))
			}, 2*time.Minute, time.Second).Should(Succeed(), "tx %d [%s] not settled on bob", i, tx.TxID)
		}
		s.II.EventuallyConnectionState("bob", database, connstate.Connected, time.Minute)
		Expect(faultrecovery.MetricSum(s.II, "bob", commitFailures)).To(Equal(failures))
	})
})

// Its own Describe, so the fault proxies and the keepalive apply to these specs only.
// Each spec heals what it partitions, so the specs share one network, see
// faultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Fabric during a network partition", Ordered, ContinueOnFailure, Label(fsc.WebSocket, partition), func() {
	var proxies *fabricfaultrecovery.FaultProxies
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := newInfrastructure()
		if err != nil {
			return nil, err
		}
		if proxies != nil {
			proxies.Close()
		}
		proxies = fabricfaultrecovery.SetFaultProxies(ii)
		return ii, nil
	})
	faultrecovery.ShareNetwork(s)
	AfterAll(func() {
		if proxies != nil {
			proxies.Close()
		}
	})

	It("detects a silent partition of the delivery peer", func() {
		s.II.EventuallyConnectionState("alice", delivery, connstate.Connected, time.Minute)

		proxies.Peer.Partition()
		DeferCleanup(proxies.Peer.Heal)
		// Only the keepalive notices: the peer pushes nothing on a quiet channel.
		s.II.EventuallyConnectionState("alice", delivery, connstate.Reconnecting,
			fabricfaultrecovery.KeepaliveTime+fabricfaultrecovery.KeepaliveTimeout+10*time.Second)

		proxies.Peer.Heal()
		s.II.EventuallyConnectionState("alice", delivery, connstate.Connected, 2*time.Minute)
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	// Heal delivers the bytes the proxy held, so bob's queries blocked in the partition
	// complete on their own connections: the spec covers the database monitor and commits
	// resuming, not the committer's retry after a lost connection, which the Postgres
	// restart specs cover.
	It("resumes commits after a Postgres partition", func() {
		// Endorsing writes to bob's database, so the tx is endorsed before the partition
		// and ordered during it.
		tx := faultrecovery.Endorse(s.II, 1)

		proxies.Postgres.Partition()
		DeferCleanup(proxies.Postgres.Heal)
		s.II.EventuallyConnectionState("bob", database, connstate.Reconnecting, time.Minute)
		faultrecovery.Order(s.II, tx)

		proxies.Postgres.Heal()
		s.II.EventuallyConnectionState("bob", database, connstate.Connected, time.Minute)
		faultrecovery.WaitFinal(s.II, tx.TxID)
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	// Alice and bob ping each other on their websocket, see
	// fabricfaultrecovery.P2PKeepaliveInterval, so a silent cut closes it, and the sessions
	// on it, within the keepalive interval plus timeout: the view in flight fails then, well
	// before EchoView's own one-minute receive timeout. Only alice's link to bob goes
	// through the proxy, so bob's responder, ended by its closed session, may report its
	// error to alice over a websocket of its own before alice's session closes; either way
	// the view fails on the closed session, not on the receive timeout.
	It("fails a view while alice is cut off from bob", func() {
		echo := faultrecovery.BlockedEcho(s.II, s.II.Client("alice"), "bob", "bob")

		proxies.Bob.Partition()
		DeferCleanup(proxies.Bob.Heal)
		var err error
		Eventually(echo, fabricfaultrecovery.P2PKeepaliveInterval+fabricfaultrecovery.P2PKeepaliveTimeout+faultrecovery.SessionCloseTimeout).Should(Receive(&err))
		Expect(err).To(MatchError(view.ErrViewExecutionFailed))
		Expect(err).To(Or(
			MatchError(ContainSubstring("session receive channel is closed")),
			MatchError(ContainSubstring("received error from remote")),
		))
		Expect(err).NotTo(MatchError(ContainSubstring("time out reached")))

		proxies.Bob.Heal()
		Eventually(func() error { return faultrecovery.Echo(s.II, false) }, faultrecovery.RecoveryTimeout, time.Second).Should(Succeed())
	})

	It("commits with 500 ms latency to the orderer", func() {
		for _, p := range proxies.Orderers {
			p.SetLatency(500 * time.Millisecond)
			DeferCleanup(p.SetLatency, time.Duration(0))
		}
		start := time.Now()
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
		// The broadcast alone passes one delayed chunk, so the latency was in effect.
		Expect(time.Since(start)).To(BeNumerically(">=", 500*time.Millisecond))

		// The ordering endpoints in the channel configuration are the proxies, so the
		// broadcast and the peers' block pulls went through them.
		var conns int
		for _, p := range proxies.Orderers {
			for _, n := range p.Connections() {
				conns += n
			}
		}
		Expect(conns).To(BeNumerically(">", 0))
	})
})

// Its own Describe, so the SmartBFT orderers apply to these specs only. The specs share
// one network, see faultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Fabric on SmartBFT orderers", Ordered, ContinueOnFailure, Label(fsc.WebSocket, bft), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return integration.Generate(
			integration.FabricFaultRecoveryPort.StartPortForNode(),
			integration.WithRaceDetection,
			fabricfaultrecovery.BFTTopology(dbPrefix)...,
		)
	})
	faultrecovery.ShareNetwork(s)

	It("orders with one BFT orderer down", func() {
		// Four orderers tolerate one fault, so the BFT broadcaster still gets a quorum.
		// nwo does not say which orderer leads, so one spec covers f = 1.
		s.II.StopOrderer(fabricfaultrecovery.BFTOrderers[1])
		DeferCleanup(s.II.StartOrderer, fabricfaultrecovery.BFTOrderers[1])
		Expect(faultrecovery.SubmitAndWaitFinal(s.II, 3)).To(HaveLen(3))
	})
})

var _ = Describe("Fault Recovery with Fabric after an identity rotation", Ordered, ContinueOnFailure, Label(fsc.WebSocket, rotation), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return integration.Generate(
			integration.FabricFaultRecoveryPort.StartPortForNode(),
			integration.WithRaceDetection,
			fabricfaultrecovery.RotationTopology(dbPrefix)...,
		)
	})
	faultrecovery.ShareNetwork(s)
	faultrecovery.RotationSpecs(s)
})
