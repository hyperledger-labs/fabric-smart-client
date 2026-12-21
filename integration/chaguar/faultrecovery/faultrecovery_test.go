/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package faultrecovery_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/common/configupdate"
	"github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/faultrecovery"
	ffaultrecovery "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery/views"
	cviews "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	nwoarma "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/arma"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	fabricnetwork "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarqs "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice"
	chaguarfinality "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ordering"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

const (
	dbPrefix = "frx"
	// replication labels the specs on replicated nodes, which run in a target of their own.
	replication = "replication"
	// partition labels the specs that cut bob's links to the committer silently through
	// fault proxies, which run in a target of their own.
	partition = "partition"
	// committerFailover labels the specs on a network where Org2 runs two committers, which
	// run in a target of their own.
	committerFailover = "committer-failover"
	// rotation labels the spec that rotates a node's identity, which changes the network for
	// good and runs in a target of its own.
	rotation = "rotation"

	// The specs that order through an Arma ordering service rather than the mock one.
	arma = "arma"
)

var (
	notification = fsc.Connection{Component: chaguarfinality.ComponentChaguarNotification}
	query        = fsc.Connection{Component: chaguarqs.ComponentChaguarQuery}
	database     = fsc.Connection{Component: connstate.ComponentDatabase}

	// bobReplicas are the replica IDs of bob in ffaultrecovery.ReplicatedFSCTopology.
	bobReplicas = []string{"fsc.bob.0", "fsc.bob.1"}
)

func newInfrastructure(topologies ...api.Topology) (*integration.Infrastructure, error) {
	ii, err := integration.New(integration.ChaguarFaultRecoveryPort.StartPortForNode(), "", topologies...)
	if err != nil {
		return nil, err
	}
	ii.RegisterPlatformFactory(nwochaguar.NewPlatformFactory())
	ii.EnableRaceDetector()
	ii.Generate()
	return ii, nil
}

// The specs share one network: each must leave it healthy, see ffaultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Chaguar", Ordered, ContinueOnFailure, Label(fsc.WebSocket), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return newInfrastructure(faultrecovery.Topology(dbPrefix)...)
	})
	ffaultrecovery.ShareNetwork(s)

	It("commits a transaction on a healthy network", func() {
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	ffaultrecovery.CrashSpecs(s, "bob")
	ffaultrecovery.CrashSpecs(s, "charlie")
	ffaultrecovery.ClientSpecs(s)
	ffaultrecovery.ViewSpecs(s)
	ffaultrecovery.DependencySpecs(s, dbPrefix)
	ffaultrecovery.HostileSpecs(s)

	It("applies a config update made while down", func() {
		n := configupdate.NetworkOf(s.II)
		original := configupdate.BatchTimeout(n)
		before := configupdate.ConfigSequenceOn(Default, s.II, "bob")

		// Bob endorses the tx, then misses the configuration change and the tx's commit.
		// The mock orderer ignores BatchTimeout, so changing it leaves ordering alone.
		tx := ffaultrecovery.Endorse(s.II, 1)
		s.II.StopFSCNode("bob")
		configupdate.SetBatchTimeout(n, original+500*time.Millisecond)
		ffaultrecovery.Order(s.II, tx)
		s.II.StartFSCNode("bob")

		// Bob's channel config monitor reads the new configuration from the committer's
		// query service on its next poll and applies it, so the sequence moves on bob too.
		configupdate.ExpectConfigSequence(s.II, before+1, "bob", "alice")
		ffaultrecovery.WaitFinal(s.II, tx.TxID)
		// A new tx needs bob to endorse it on the new configuration.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))

		// Leave the shared network's BatchTimeout as this spec found it.
		configupdate.SetBatchTimeout(n, original)
		configupdate.ExpectConfigSequence(s.II, before+2, "alice", "bob")
	})

	It("resumes commits after Postgres restart", func() {
		db := ffaultrecovery.DBName(dbPrefix, "bob")

		// Endorsing writes to bob's database, so the txs are endorsed before the outage
		// and ordered during it.
		txs := make([]*views.Endorsed, 3)
		for i := range txs {
			txs[i] = ffaultrecovery.Endorse(s.II, i)
		}

		s.II.StopPostgres(db)
		// Starting a running container does nothing, so this is safe once the spec has
		// restarted the database, and brings it back if the spec fails during the outage.
		DeferCleanup(s.II.StartPostgres, db)
		s.II.EventuallyConnectionState("bob", database, connstate.Reconnecting, time.Minute)
		txIDs := make([]string, len(txs))
		for i, tx := range txs {
			txIDs[i] = ffaultrecovery.Order(s.II, tx)
		}

		// A Chaguar node learns finality from the committer's notification and query
		// services, not from its own database, so bob settles the txs while its database is
		// still down.
		for i, txID := range txIDs {
			ffaultrecovery.ExpectSettled(s.II, "bob", txID, i)
		}

		s.II.StartPostgres(db)
		s.II.EventuallyConnectionState("bob", database, connstate.Connected, time.Minute)
		// Endorsing writes to bob's database, so a new tx commits only once it is back.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("keeps committing while another org's committer is down", func() {
		committers := nwochaguar.GetPlatform(s.II)
		committers.StopCommitter(faultrecovery.Org2Committer)
		// Starting running services fails, so the cleanup restarts them only if the spec
		// fails while they are down.
		down := true
		DeferCleanup(func() {
			if down {
				committers.StartCommitter(faultrecovery.Org2Committer)
			}
		})
		s.II.EventuallyConnectionState("bob", notification, connstate.Reconnecting, time.Minute)

		// Bob endorses without its committer; alice's committer reports the txs final.
		txIDs := make([]string, 3)
		for i := range txIDs {
			txIDs[i] = ffaultrecovery.Order(s.II, ffaultrecovery.Endorse(s.II, i))
		}
		ffaultrecovery.WaitFinalOn(s.II, "alice", txIDs...)
		s.II.EventuallyConnectionState("alice", notification, connstate.Connected, time.Minute)

		// Org2's committer catches up from the orderer, so bob settles the txs too.
		committers.StartCommitter(faultrecovery.Org2Committer)
		down = false
		s.II.EventuallyConnectionState("bob", notification, connstate.Connected, time.Minute)
		for i, txID := range txIDs {
			ffaultrecovery.ExpectSettled(s.II, "bob", txID, i)
		}
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("survives committer restart", func() {
		committer := nwochaguar.GetPlatform(s.II)
		tx := ffaultrecovery.Endorse(s.II, 1)

		// Bob's finality call starts while the committer is down, and the transaction is
		// ordered after the restart, so the restarted sidecar has to deliver it.
		s.II.EventuallyConnectionState("bob", query, connstate.Connected, time.Minute)
		committer.StopCommitter()
		s.II.EventuallyConnectionState("bob", notification, connstate.Reconnecting, time.Minute)
		final := make(chan error, 1)
		go func() {
			// Covers the wait below, StartCommitter, and ordering. The listener itself is
			// settled Unknown once the notification service's listenerTTL (2 min) passes.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			_, err := s.II.Client("bob").CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: tx.TxID}))
			final <- err
		}()
		// Bob's query connection goes Reconnecting once a query fails against the stopped
		// committer: his finality call's status check or his channel config poll, whichever
		// runs first. Nothing reports that the listener is registered, so the restart can
		// overtake the registration; the listener is then settled through the restarted
		// committer either way.
		s.II.EventuallyConnectionState("bob", query, connstate.Reconnecting, time.Minute)
		committer.StartCommitter()

		ffaultrecovery.Order(s.II, tx)
		// The finality view fails unless the listener is told Valid.
		Eventually(final, 5*time.Minute).Should(Receive(BeNil()))
		s.II.EventuallyConnectionState("bob", notification, connstate.Connected, time.Minute)
	})
})

// Bob's two replicas sit behind a load balancer; alice has two replicas without one. The
// specs share one network and must leave every replica running, see
// ffaultrecovery.ShareNetwork. A Chaguar node keeps no ledger state, so ffaultrecovery.Query
// and the finality of a tx already final answer from the committer's query service on
// every replica. What a replica holds of its own is its notification stream and its
// database connection, which expectStreamedFinality and the connection states check. Each
// replica of bob reaches the committer's notification service through a proxy of its own,
// so a spec can cut the stream of one replica.
var _ = Describe("Fault Recovery with Chaguar and replicas", Ordered, ContinueOnFailure, Label(fsc.WebSocket, replication), func() {
	var notificationProxies ffaultrecovery.ReplicaProxies
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := newInfrastructure(faultrecovery.ReplicatedTopology(dbPrefix)...)
		if err != nil {
			return nil, err
		}
		notificationProxies.Close()
		notificationProxies = faultrecovery.SetReplicaNotificationProxies(ii)
		return ii, nil
	})
	ffaultrecovery.ShareNetwork(s)
	AfterAll(func() { notificationProxies.Close() })

	It("commits through the load balancer", func() {
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 10)).To(HaveLen(10))
		// Alice multiplexes her sessions to bob over one connection, held by one replica.
		Expect(s.II.FscPlatform.LoadBalancer("bob").Connections()).To(HaveLen(1))
		expectStreamedFinality(s.II)
	})

	ffaultrecovery.FailoverSpecs(s, notification, func() ffaultrecovery.ReplicaProxies { return notificationProxies })

	It("settles txs ordered while Postgres is down on every replica", func() {
		db := ffaultrecovery.DBName(dbPrefix, "bob")
		// Endorsing writes to bob's database, so these txs are endorsed before the outage
		// and ordered during it, while bob's responder waits on their finality.
		txs := make([]*views.Endorsed, 3)
		for i := range txs {
			txs[i] = ffaultrecovery.Endorse(s.II, i)
		}

		s.II.StopPostgres(db)
		down := true
		// A failure during the outage would leave the database down for the next spec.
		DeferCleanup(func() {
			if down {
				s.II.StartPostgres(db)
			}
		})
		for _, r := range bobReplicas {
			s.II.EventuallyConnectionState(r, database, connstate.Reconnecting, time.Minute)
		}
		during := make([]string, len(txs))
		for i, tx := range txs {
			during[i] = ffaultrecovery.Order(s.II, tx)
		}
		s.II.StartPostgres(db)
		down = false
		for _, r := range bobReplicas {
			s.II.EventuallyConnectionState(r, database, connstate.Connected, time.Minute)
		}

		for _, r := range bobReplicas {
			for i, txID := range during {
				ffaultrecovery.ExpectSettled(s.II, r, txID, i)
			}
		}
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 3)).To(HaveLen(3))
	})

	// Query and the finality of a tx already final answer from the committer's query
	// service, so the rolling restart specs show that the committer holds the txs; the
	// streamed finality shows that each restarted replica serves again.
	ffaultrecovery.RollingRestartSpecs(s, notification)

	It("streams finality on every replica after the rolling restart", func() {
		expectStreamedFinality(s.II)
	})
})

// Its own Describe, so the fault proxies and the keepalive apply to these specs only.
// Each spec heals what it partitions, so the specs share one network, see
// ffaultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Chaguar during a network partition", Ordered, ContinueOnFailure, Label(fsc.WebSocket, partition), func() {
	var proxies *faultrecovery.FaultProxies
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := newInfrastructure(faultrecovery.Topology(dbPrefix)...)
		if err != nil {
			return nil, err
		}
		if proxies != nil {
			proxies.Close()
		}
		proxies = faultrecovery.SetFaultProxies(ii)
		return ii, nil
	})
	ffaultrecovery.ShareNetwork(s)
	AfterAll(func() {
		if proxies != nil {
			proxies.Close()
		}
	})

	It("detects a silent partition of the notification stream", func() {
		s.II.EventuallyConnectionState("bob", notification, connstate.Connected, time.Minute)

		proxies.Notification.Partition()
		DeferCleanup(proxies.Notification.Heal)
		// Only the keepalive notices: the committer pushes nothing while no tx is ordered.
		s.II.EventuallyConnectionState("bob", notification, connstate.Reconnecting,
			faultrecovery.KeepaliveTime+faultrecovery.KeepaliveTimeout+10*time.Second)

		proxies.Notification.Heal()
		s.II.EventuallyConnectionState("bob", notification, connstate.Connected, 2*time.Minute)
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})
})

// expectStreamedFinality checks that the notification stream of every replica of bob
// answers a subscription: each replica's finality view registers its listener before a new
// tx is ordered, so the query service cannot settle it at registration, and a replica
// whose stream is down would hold the listener past the view's timeout.
func expectStreamedFinality(ii *integration.Infrastructure) {
	type result struct {
		replica string
		err     error
	}
	tx := ffaultrecovery.Endorse(ii, 1)
	final := make(chan result, len(bobReplicas))
	for _, r := range bobReplicas {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, err := ii.Client(r).CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: tx.TxID}))
			final <- result{r, err}
		}()
	}
	// ponytail: nothing reports that a listener is registered, so this sleep covers the
	// registration's status query. A view that registers late still settles Valid from the
	// query service, so a short sleep weakens the check without failing it.
	time.Sleep(2 * time.Second)
	ffaultrecovery.Order(ii, tx)
	for range bobReplicas {
		var res result
		EventuallyWithOffset(1, final, 2*time.Minute).Should(Receive(&res))
		ExpectWithOffset(1, res.err).NotTo(HaveOccurred(), "finality of [%s] on [%s]", tx.TxID, res.replica)
	}
	for _, r := range bobReplicas {
		ii.EventuallyConnectionState(r, notification, connstate.Connected, time.Minute)
	}
}

// Org2 runs two committers, so bob and charlie list both. The specs share one network, see
// ffaultrecovery.ShareNetwork.
var _ = Describe("Fault Recovery with Chaguar and two committers in one organization", Ordered, ContinueOnFailure, Label(fsc.WebSocket, committerFailover), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return newInfrastructure(faultrecovery.CommitterFailoverTopology(dbPrefix)...)
	})
	ffaultrecovery.ShareNetwork(s)

	It("fails over to the organization's second committer", func() {
		committers := nwochaguar.GetPlatform(s.II)
		secondNotification, secondQuery := faultrecovery.CommitterEndpoints(s.II, "Org2", faultrecovery.Org2SecondCommitter)

		// Bob endorses the txs and starts waiting for their finality while both committers run.
		// Nothing reports when his listeners are registered, so the stop below may come before
		// or after; either way bob can learn the txs' finality only through the second committer.
		txs := make([]*views.Endorsed, 3)
		for i := range txs {
			txs[i] = ffaultrecovery.Endorse(s.II, i)
		}
		finals := make([]chan error, len(txs))
		for i, tx := range txs {
			finals[i] = make(chan error, 1)
			go func() {
				// Covers the failover and ordering; a listener is settled Unknown only after
				// the notification service's listenerTTL (2 min).
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				_, err := s.II.Client("bob").CallView(ctx, "finality", common.JSONMarshall(&cviews.Finality{TxID: tx.TxID}))
				finals[i] <- err
			}()
		}

		committers.StopCommitter(faultrecovery.Org2Committer)
		down := true
		// Restarts the first committer only if the spec fails while it is down.
		DeferCleanup(func() {
			if down {
				committers.StartCommitter(faultrecovery.Org2Committer)
			}
		})

		// Ordered after the stop, so bob can only learn their finality through the second
		// committer.
		for i, tx := range txs {
			ffaultrecovery.Order(s.II, tx)
			ffaultrecovery.ExpectSettled(s.II, "bob", tx.TxID, i)
		}
		for _, final := range finals {
			Eventually(final, 5*time.Minute).Should(Receive(BeNil()))
		}
		s.II.EventuallyConnectionState("bob", fsc.Connection{Component: chaguarfinality.ComponentChaguarNotification, Endpoint: secondNotification}, connstate.Connected, time.Minute)
		s.II.EventuallyConnectionState("bob", fsc.Connection{Component: chaguarqs.ComponentChaguarQuery, Endpoint: secondQuery}, connstate.Connected, time.Minute)

		// The ledger API moves to the second committer too: LedgerOf succeeds only if
		// GetBlockByTxID, GetTxByID, GetBlockchainInfo and GetBlockByNumber all answer while the
		// first committer is down. BlockHasTx is not checked: a Chaguar envelope parsed from
		// block data carries no txID, so it is false on Chaguar whichever committer answers.
		ledger := ffaultrecovery.LedgerOf(s.II, "bob", txs[0].TxID, "unknown-tx")
		Expect(ledger.LedgerHeight).To(BeNumerically(">", ledger.BlockNumber))

		committers.StartCommitter(faultrecovery.Org2Committer)
		down = false
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})
})

var _ = Describe("Fault Recovery with Chaguar after an identity rotation", Ordered, ContinueOnFailure, Label(fsc.WebSocket, rotation), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return newInfrastructure(faultrecovery.RotationTopology(dbPrefix)...)
	})
	ffaultrecovery.ShareNetwork(s)
	ffaultrecovery.RotationSpecs(s)
})

// The specs that order through a real Arma ordering service. They share a network of
// their own, because it orders through a container the other networks do not run.
var _ = Describe("Fault Recovery with Chaguar and the Arma orderer", Ordered, ContinueOnFailure, Label(fsc.WebSocket, arma), func() {
	s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return newInfrastructure(faultrecovery.ArmaTopology(dbPrefix)...)
	})
	ffaultrecovery.ShareNetwork(s)

	// The router and consenter specs fault party 4. Party 1 leads consensus in view 0 and party 2 runs the
	// primary batcher in term 0, so faulting either would also test a leader change,
	// which Arma's own tests cover.
	const party = 4

	It("keeps ordering while a router is down", func() {
		p := nwochaguar.GetPlatform(s.II)
		routerOf := func(party int) fsc.Connection {
			return fsc.Connection{
				Component: ordering.ComponentOrderer,
				Endpoint:  p.Network.OrdererAddress(p.Network.Orderers[party-1], fabricnetwork.ListenPort),
			}
		}
		router := routerOf(party)
		// Alice holds a stream to every router once she has broadcast.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
		s.II.EventuallyConnectionState("alice", router, connstate.Connected, time.Minute)

		// Starting a running node does nothing, so the cleanup is safe after the restart.
		DeferCleanup(p.StartOrdererParty, party, nwoarma.RoleRouter)
		p.StopOrdererParty(party, nwoarma.RoleRouter)
		// Three of four routers make the BFT threshold.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 3)).To(HaveLen(3))
		s.II.EventuallyConnectionState("alice", router, connstate.Reconnecting, time.Minute)
		for other := 1; other < party; other++ {
			s.II.EventuallyConnectionState("alice", routerOf(other), connstate.Connected, time.Minute)
		}

		p.StartOrdererParty(party, nwoarma.RoleRouter)
		// Alice dials the router again only when she broadcasts, and the first dial may
		// fail while the router is still starting.
		Eventually(func(g Gomega) {
			_, err := ffaultrecovery.TrySubmit(s.II, 1)
			g.Expect(err).NotTo(HaveOccurred())
			families, err := s.II.WebClient("alice").Metrics()
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(fsc.ParseConnectionState(families, router)).To(HaveEach(connstate.Connected))
		}).WithTimeout(ffaultrecovery.RecoveryTimeout).WithPolling(time.Second).Should(Succeed(),
			"alice never reconnected to the restarted router")
	})

	It("does not wait for a hung router", func() {
		// Below the broadcaster's 10 s send timeout, so a broadcast that waited for the
		// hung router would fail the spec.
		const maxBroadcast = 5 * time.Second
		p := nwochaguar.GetPlatform(s.II)
		// Resuming a running node does nothing, so the cleanup is safe after the resume.
		DeferCleanup(p.ResumeOrdererParty, party, nwoarma.RoleRouter)
		p.PauseOrdererParty(party, nwoarma.RoleRouter)

		txIDs := make([]string, 10)
		for i := range txIDs {
			tx := ffaultrecovery.Endorse(s.II, i)
			start := time.Now()
			txIDs[i] = ffaultrecovery.Broadcast(s.II, tx)
			Expect(time.Since(start)).To(BeNumerically("<", maxBroadcast), "broadcast %d waited for the hung router", i)
		}
		ffaultrecovery.WaitFinal(s.II, txIDs...)

		p.ResumeOrdererParty(party, nwoarma.RoleRouter)
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("keeps ordering while a consenter is down", func() {
		p := nwochaguar.GetPlatform(s.II)
		// Party 3 is neither leader nor primary batcher either, see party.
		const other = 3
		DeferCleanup(p.StartOrdererParty, party, nwoarma.RoleConsenter)
		p.StopOrdererParty(party, nwoarma.RoleConsenter)
		// Three of four consenters make a SmartBFT quorum.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 3)).To(HaveLen(3))

		// The restarted consenter catches up on the decisions it missed. With another
		// consenter down, the quorum needs it, so ordering shows that it did. It takes part
		// only once the leader reaches it again, which can take more than one decision, so
		// the other consenter goes down only after the restarted one has committed one.
		restarted := time.Now()
		p.StartOrdererParty(party, nwoarma.RoleConsenter)
		Eventually(func() bool {
			ffaultrecovery.SubmitAndWaitFinal(s.II, 1)
			return p.ConsenterCommittedSince(party, restarted)
		}).WithTimeout(2*time.Minute).WithPolling(time.Second).Should(BeTrue(), "the restarted consenter of party %d committed no decision", party)
		DeferCleanup(p.StartOrdererParty, other, nwoarma.RoleConsenter)
		p.StopOrdererParty(other, nwoarma.RoleConsenter)
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
		p.StartOrdererParty(other, nwoarma.RoleConsenter)
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})

	It("keeps delivering blocks while the assembler a sidecar pulls from is down", func() {
		p := nwochaguar.GetPlatform(s.II)
		// Org2's sidecar pulls blocks from one assembler it picks at random, and only
		// headers from the others. Stopping that one assembler, whichever party it
		// belongs to, leaves consensus alone.
		source := p.DataBlockSource(faultrecovery.Org2Committer)
		DeferCleanup(p.StartOrdererParty, source, nwoarma.RoleAssembler)
		p.StopOrdererParty(source, nwoarma.RoleAssembler)

		// Bob settles the txs only once Org2's sidecar pulls blocks from another assembler.
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 3)).To(HaveLen(3))
		Expect(p.DataBlockSource(faultrecovery.Org2Committer)).NotTo(Equal(source))
		s.II.EventuallyConnectionState("alice", notification, connstate.Connected, time.Minute)
		s.II.EventuallyConnectionState("bob", notification, connstate.Connected, time.Minute)

		p.StartOrdererParty(source, nwoarma.RoleAssembler)
		Expect(ffaultrecovery.SubmitAndWaitFinal(s.II, 1)).To(HaveLen(1))
	})
})
