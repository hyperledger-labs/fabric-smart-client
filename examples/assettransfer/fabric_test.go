/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package assettransfer_test

import (
	"encoding/base64"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/examples"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/client"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	nwofsc "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres/postgrestest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type node = [2]string

var _ = Describe("EndToEnd", func() {
	// websocket only: this suite's p2p usage goes through the same
	// platform/fabric/services/state code path that fabric/iou exercises under
	// libp2p, so a second transport here buys a Fabric bootstrap and no coverage.
	Describe("Asset transfer with views on Fabric", Label(nwofsc.WebSocket), func() {
		s := newViewSuite(integration.NoReplication)
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("issues an asset and transfers it after a sell and buy agreement", s.TestSucceeded)
	})

	Describe("Asset transfer with views on Fabric with replicas", Label(nwofsc.WebSocket), func() {
		s := newViewSuite(&integration.ReplicationOptions{
			ReplicationFactors: map[string]int{
				"issuer": 2,
				"alice":  3,
				"bob":    2,
			},
			SQLConfigs: map[string]*postgrestest.ContainerConfig{
				"alice": postgrestest.DefaultConfig(postgrestest.WithDBName("alice-db")),
				"bob":   postgrestest.DefaultConfig(postgrestest.WithDBName("bob-db")),
			},
		})

		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		// One spec: alice.0 agrees to sell and alice.1 transfers, which exercises the
		// cross-replica read that replication adds. Permuting the indices adds nothing.
		It("transfers an asset from a replica other than the one that agreed to sell it", func() {
			s.TestSucceededWithUsers(node{"issuer", "fsc.issuer.0"}, node{"alice", "fsc.alice.0"}, node{"bob", "fsc.bob.0"}, node{"alice", "fsc.alice.1"})
		})
	})
})

type viewSuite struct {
	*integration.TestSuite
}

func newViewSuite(replicationOpts *integration.ReplicationOptions) *viewSuite {
	return &viewSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return integration.Generate(examples.AssetTransferPort.StartPortForNode(), integration.WithRaceDetection, assettransfer.FabricTopology(replicationOpts)...)
	})}
}

func (s *viewSuite) TestSucceeded() {
	s.TestSucceededWithUsers(node{"issuer", "issuer"}, node{"alice", "alice"}, node{"bob", "bob"}, node{"alice", "alice"})
}

func (s *viewSuite) TestSucceededWithUsers(issuer, seller, buyer, transferringUser node) {
	runViewFlow(s.II, issuer, seller, buyer, transferringUser)
}

// runViewFlow runs the view version end to end. Each node is a pair of the
// FSC node's name, whose identity takes part, and the name of the node or
// replica whose view service the call goes to.
func runViewFlow(ii *integration.Infrastructure, issuerNode, sellerNode, buyerNode, transferNode node) {
	approver := ii.Identity("approver")
	newClient := func(n node) *client.Client { return client.New(ii.Client(n[1]), ii.Identity(n[0]), approver) }
	issuer, seller, buyer, transferrer := newClient(issuerNode), newClient(sellerNode), newClient(buyerNode), newClient(transferNode)

	By("the issuer issues an asset to the seller")
	txID, err := issuer.Issue(&states.Asset{
		ObjectType:        "coin",
		ID:                "1234",
		Owner:             seller.Identity(),
		PublicDescription: "Coin",
		PrivateProperties: []byte("Hello World!!!"),
	})
	Expect(err).ToNot(HaveOccurred())
	Expect(seller.IsTxFinal(txID)).To(Succeed())

	By("the approver refuses a second issue of the asset ID")
	_, err = issuer.Issue(&states.Asset{ObjectType: "coin", ID: "1234", Owner: buyer.Identity(), PublicDescription: "Copy"})
	Expect(err).To(MatchError(ContainSubstring("already exists")))

	By("of two concurrent issues of a new asset ID, exactly one commits")
	errs := make(chan error, 2)
	for _, owner := range []view.Identity{seller.Identity(), buyer.Identity()} {
		go func() {
			_, err := issuer.Issue(&states.Asset{ObjectType: "coin", ID: "5678", Owner: owner, PublicDescription: "Coin"})
			errs <- err
		}()
	}
	// The approver refuses the second if the first committed before it was
	// built; otherwise both are endorsed and the ledger rejects the second.
	Expect([]error{<-errs, <-errs}).To(ConsistOf(BeNil(), MatchError(Or(ContainSubstring("already exists"), ContainSubstring("invalid")))))

	By("the seller agrees to sell at 100")
	nonce, err := state.CreateNonce()
	Expect(err).ToNot(HaveOccurred())
	tradeID := base64.StdEncoding.EncodeToString(nonce)
	agreementID, err := seller.AgreeToSell(&states.AgreementToSell{TradeID: tradeID, ID: "1234", Price: 100})
	Expect(err).ToNot(HaveOccurred())

	By("the buyer agrees to buy at 90, and the transfer fails")
	_, err = buyer.AgreeToBuy(&states.AgreementToBuy{TradeID: tradeID, ID: "1234", Price: 90})
	Expect(err).ToNot(HaveOccurred())
	Expect(transferrer.Transfer("1234", agreementID, buyer.Identity())).To(MatchError(ContainSubstring("to match the sell price")))

	By("the buyer agrees to buy at 100, and the transfer succeeds")
	_, err = buyer.AgreeToBuy(&states.AgreementToBuy{TradeID: tradeID, ID: "1234", Price: 100})
	Expect(err).ToNot(HaveOccurred())
	Expect(transferrer.Transfer("1234", agreementID, buyer.Identity())).To(Succeed())

	By("the buyer owns the asset, and the seller no longer does")
	Eventually(func(g Gomega) {
		info, err := buyer.ReadAsset("1234")
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(info.Mine).To(BeTrue())
		g.Expect(info.Asset.PublicDescription).To(Equal("Coin"))
	}).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(Succeed())
	info, err := seller.ReadAsset("1234")
	Expect(err).ToNot(HaveOccurred())
	Expect(info.Mine).To(BeFalse())

	By("the transfer consumed the agreement to sell")
	Expect(transferrer.Transfer("1234", agreementID, buyer.Identity())).To(HaveOccurred())

	By("the approver refuses an agreement to sell from the old owner")
	// Until the approver's vault has the transfer, it refuses on the version.
	Eventually(func() error {
		_, err := seller.AgreeToSell(&states.AgreementToSell{TradeID: tradeID, ID: "1234", Price: 100})
		return err
	}).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(MatchError(ContainSubstring("to agree to sell it")))
}
