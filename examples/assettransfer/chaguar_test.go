/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package assettransfer_test

import (
	. "github.com/onsi/ginkgo/v2"

	"github.com/hyperledger-labs/fabric-smart-client/examples"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer"
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	nwofsc "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

var _ = Describe("EndToEnd", func() {
	Describe("Asset transfer with views on Chaguar", Label(nwofsc.WebSocket, "chaguar"), func() {
		s := newChaguarSuite(false)
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("issues an asset and transfers it after a sell and buy agreement", s.TestSucceeded)
	})

	// alice and bob hold Aries (BBS+) credentials on BLS12_381_BBS. The
	// approver verifies their signatures with the channel's Idemix MSP, which
	// names no curve.
	Describe("Asset transfer with views on Chaguar with Idemix Aries identities", Label(nwofsc.WebSocket, "chaguar"), func() {
		s := newChaguarSuite(true)
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("issues an asset and transfers it after a sell and buy agreement", s.TestSucceeded)
	})
})

type chaguarSuite struct {
	*integration.TestSuite
}

// newChaguarSuite runs ChaguarTopology; with aries, its Idemix organization
// issues Aries credentials.
func newChaguarSuite(aries bool) *chaguarSuite {
	return &chaguarSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		topologies := assettransfer.ChaguarTopology()
		for _, t := range topologies {
			if ct, ok := t.(*nwochaguar.Topology); ok {
				for _, org := range ct.Organizations {
					org.IdemixAries = aries && org.MSPType == "idemix"
				}
			}
		}
		ii, err := integration.New(examples.AssetTransferPort.StartPortForNode(), "", topologies...)
		if err != nil {
			return nil, err
		}

		ii.RegisterPlatformFactory(nwochaguar.NewPlatformFactory())

		ii.Generate()

		return ii, nil
	})}
}

func (s *chaguarSuite) TestSucceeded() {
	runViewFlow(s.II, node{"issuer", "issuer"}, node{"alice", "alice"}, node{"bob", "bob"}, node{"alice", "alice"})
}
