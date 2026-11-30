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
	nwofabricx "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabricx"
	nwofsc "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

var _ = Describe("EndToEnd", func() {
	Describe("Asset transfer with views on Chaguar", Label(nwofsc.WebSocket, "fabricx"), func() {
		s := newFabricXSuite()
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("issues an asset and transfers it after a sell and buy agreement", s.TestSucceeded)
	})
})

type fabricXSuite struct {
	*integration.TestSuite
}

func newFabricXSuite() *fabricXSuite {
	return &fabricXSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(examples.AssetTransferPort.StartPortForNode(), "", assettransfer.FabricXTopology()...)
		if err != nil {
			return nil, err
		}

		ii.RegisterPlatformFactory(nwofabricx.NewPlatformFactory())

		ii.Generate()

		return ii, nil
	})}
}

func (s *fabricXSuite) TestSucceeded() {
	runViewFlow(s.II, node{"issuer", "issuer"}, node{"alice", "alice"}, node{"bob", "bob"}, node{"alice", "alice"})
}
