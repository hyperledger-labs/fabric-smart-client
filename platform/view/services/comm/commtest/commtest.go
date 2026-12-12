/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package commtest is the conformance kit and benchmark of a P2P host (comm/driver.P2PHost).
// Run checks that FSC's comm layer works over the hosts a test builds; Bench measures it. A
// host implementation calls both from its own tests, in any module.
package commtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// Run runs the conformance rounds, each as a parallel subtest of t on hosts of its own.
// newHosts returns n new hosts, not started, that can open streams to each other, and the
// address each one listens at, in the same order; a host's ID is its PeerID. Run starts and
// stops the hosts. A round fails t when the comm layer over the hosts loses, reorders or
// corrupts a message, or does not deliver it in time. The rounds are parallel subtests, so
// they run after Run returns: newHosts releases what it builds with tb.Cleanup, not with a
// defer in the caller.
func Run(t *testing.T, newHosts func(tb testing.TB, n int) ([]driver.P2PHost, []driver.PeerIPAddress)) {
	t.Helper()
	rounds := []struct {
		name  string
		nodes int
		run   func(t *testing.T, nodes []*comm.HostNode)
	}{
		{"Sessions", 2, func(t *testing.T, n []*comm.HostNode) { t.Helper(); sessionsTestRound(t, n[0], n[1]) }},
		{"SessionsForMPC", 2, func(t *testing.T, n []*comm.HostNode) { t.Helper(); sessionsForMPCTestRound(t, n[0], n[1]) }},
		{"SessionsMultipleMessages", 2, func(t *testing.T, n []*comm.HostNode) { t.Helper(); sessionsMultipleMessagesTestRound(t, n[0], n[1]) }},
		{"SessionsNodes", 3, func(t *testing.T, n []*comm.HostNode) { t.Helper(); sessionsNodesTestRound(t, n[0], n[1:], 50) }},
		{"SessionTwoParties", 2, func(t *testing.T, n []*comm.HostNode) { t.Helper(); sessionTwoParties(t, n...) }},
	}
	t.Run("P2PLayer", func(t *testing.T) {
		t.Parallel()
		hosts, addresses := newHosts(t, 2)
		require.Len(t, hosts, 2)
		require.Len(t, addresses, 2)
		p2pLayerRound(t, hosts, addresses)
	})
	for _, r := range rounds {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			hosts, addresses := newHosts(t, r.nodes)
			require.Len(t, hosts, r.nodes)
			r.run(t, newNodes(t, hosts, addresses))
		})
	}
}

// newNodes builds comm nodes, not started, on hosts, listening at addresses, and stops them
// when tb ends.
func newNodes(tb testing.TB, hosts []driver.P2PHost, addresses []driver.PeerIPAddress) []*comm.HostNode {
	tb.Helper()
	require.Len(tb, addresses, len(hosts))
	nodes := make([]*comm.HostNode, len(hosts))
	for i, h := range hosts {
		p, err := comm.NewNode(context.Background(), h, &disabled.Provider{})
		require.NoError(tb, err)
		tb.Cleanup(func() { _ = p.Stop(context.Background()) })
		nodes[i] = &comm.HostNode{P2PNode: p, ID: h.PeerID(), Address: addresses[i]}
	}
	return nodes
}
