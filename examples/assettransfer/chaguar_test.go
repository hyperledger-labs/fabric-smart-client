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
		s := newChaguarSuite()
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("issues an asset and transfers it after a sell and buy agreement", s.TestSucceeded)
	})
})

type chaguarSuite struct {
	*integration.TestSuite
}

func newChaguarSuite() *chaguarSuite {
	return &chaguarSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(examples.AssetTransferPort.StartPortForNode(), "", assettransfer.ChaguarTopology()...)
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
