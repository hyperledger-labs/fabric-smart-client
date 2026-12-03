/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package signedpingpong_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/examples"
	"github.com/hyperledger-labs/fabric-smart-client/examples/signedpingpong"
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

var _ = Describe("EndToEnd", func() {
	// websocket only: the views sign and verify at the application layer. The
	// transport-specific part, resolving a PKID to an identity through the
	// endpoint service, runs for every inbound libp2p session in
	// integration/fsc/pingpong, and
	// platform/view/services/comm/host/libp2p/sig_exchange_test.go covers the
	// signed exchange, including LocalPKID, on libp2p hosts.
	Describe("Network-based Signed Ping Pong", Label(fsc.WebSocket), func() {
		s := integration.NewTestSuite(func() (*integration.Infrastructure, error) {
			return integration.Generate(examples.SignedPingPongPort.StartPortForNode(), integration.WithRaceDetection, signedpingpong.Topology()...)
		})
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)

		It("signs and verifies messages with the identities of the session's PKIDs", func() {
			res, err := s.II.Client("alice").CallView(context.Background(), "signedInit", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(common.JSONUnmarshalString(res)).To(BeEquivalentTo("OK"))
		})
	})
})
