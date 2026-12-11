/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package assettransfer_test

import (
	"crypto/rand"
	"encoding/base64"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/examples"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/ccviews"
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

var _ = Describe("EndToEnd", func() {
	// websocket only: this suite registers no responders and never opens a
	// session -- its views only invoke chaincode -- so no FSC-to-FSC traffic
	// crosses the p2p layer and the transport is irrelevant to what it asserts.
	Describe("Asset transfer with a chaincode", Label(fsc.WebSocket), func() {
		s := newChaincodeSuite()
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)
		It("transfers an asset only once the sell and buy prices match", s.TestSucceeded)
	})
})

type chaincodeSuite struct {
	*integration.TestSuite
}

func newChaincodeSuite() *chaincodeSuite {
	return &chaincodeSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		return integration.Generate(examples.AssetTransferPort.StartPortForNode(), integration.WithRaceDetection, assettransfer.ChaincodeTopology()...)
	})}
}

func (s *chaincodeSuite) TestSucceeded() {
	alice := ccviews.NewClient(s.II.Client("alice"), s.II.Identity("alice"))
	bob := ccviews.NewClient(s.II.Client("bob"), s.II.Identity("bob"))
	// Create an asset

	// - Operate from Alice (Org1)
	nonce := randomBytes()
	ap := &ccviews.AssetProperties{
		ObjectType: "asset_properties",
		ID:         "asset1",
		Color:      "blue",
		Size:       35,
		Salt:       nonce,
	}
	Expect(alice.CreateAsset(ap, "A new asset for Org1MSP")).ToNot(HaveOccurred())

	ap2, err := alice.ReadAssetPrivateProperties(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(ap2).To(BeEquivalentTo(ap))

	asset, err := alice.ReadAsset(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(asset.ID).To(BeEquivalentTo(ap.ID))
	Expect(asset.ObjectType).To(BeEquivalentTo("asset"))
	Expect(asset.PublicDescription).To(BeEquivalentTo("A new asset for Org1MSP"))
	Expect(asset.OwnerOrg).To(BeEquivalentTo("Org1MSP"))

	Expect(alice.ChangePublicDescription(ap.ID, "This asset is for sale")).ToNot(HaveOccurred())
	asset, err = alice.ReadAsset(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(asset.ID).To(BeEquivalentTo(ap.ID))
	Expect(asset.ObjectType).To(BeEquivalentTo("asset"))
	Expect(asset.PublicDescription).To(BeEquivalentTo("This asset is for sale"))

	// - Operate from Bob (Org2)
	asset, err = bob.ReadAsset(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(asset.ID).To(BeEquivalentTo(ap.ID))
	Expect(asset.ObjectType).To(BeEquivalentTo("asset"))
	Expect(asset.PublicDescription).To(BeEquivalentTo("This asset is for sale"))
	Expect(asset.OwnerOrg).To(BeEquivalentTo("Org1MSP"))

	Expect(bob.ChangePublicDescription(ap.ID, "This asset is NOT for sale")).To(HaveOccurred())

	// Agree to sell the asset

	nonce = randomBytes()
	tradeID := base64.StdEncoding.EncodeToString(nonce)

	// Alice (Org1) agrees to sell
	assetPriceSell := &ccviews.AssetPrice{
		AssetID: ap.ID,
		TradeID: tradeID,
		Price:   110,
	}
	err = alice.AgreeToSell(assetPriceSell)
	Expect(err).ToNot(HaveOccurred())

	// Bob (Org2) agrees to buy
	assetPriceBuy := &ccviews.AssetPrice{
		AssetID: ap.ID,
		TradeID: tradeID,
		Price:   100,
	}
	err = bob.AgreeToBuy(assetPriceBuy)
	Expect(err).ToNot(HaveOccurred())

	// Transfer the asset from Alice (Org1) to Bob (Org2)
	err = alice.Transfer(ap, assetPriceSell, bob.Identity())
	Expect(err).To(HaveOccurred())

	// Alice (Org1) agrees to sell
	assetPriceSell.Price = 100
	err = alice.AgreeToSell(assetPriceSell)
	Expect(err).ToNot(HaveOccurred())

	// Transfer the asset from Alice (Org1) to Bob (Org2)
	err = alice.Transfer(ap, assetPriceSell, bob.Identity())
	Expect(err).ToNot(HaveOccurred())

	// Update the asset description as Bob (Org2)
	asset, err = bob.ReadAsset(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(asset.ID).To(BeEquivalentTo(ap.ID))
	Expect(asset.ObjectType).To(BeEquivalentTo("asset"))
	Expect(asset.PublicDescription).To(BeEquivalentTo("This asset is for sale"))
	Expect(asset.OwnerOrg).To(BeEquivalentTo("Org2MSP"))

	ap2, err = bob.ReadAssetPrivateProperties(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(ap2).To(BeEquivalentTo(ap))

	Expect(bob.ChangePublicDescription(ap.ID, "This asset is not for sale")).ToNot(HaveOccurred())
	asset, err = bob.ReadAsset(ap.ID)
	Expect(err).ToNot(HaveOccurred())
	Expect(asset.ID).To(BeEquivalentTo(ap.ID))
	Expect(asset.ObjectType).To(BeEquivalentTo("asset"))
	Expect(asset.PublicDescription).To(BeEquivalentTo("This asset is not for sale"))
}

// randomBytes returns 24 random bytes, for salts and trade IDs.
func randomBytes() []byte {
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return b
}
