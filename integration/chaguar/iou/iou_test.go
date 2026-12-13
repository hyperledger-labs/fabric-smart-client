/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iou_test

import (
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/common/iou"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/network"
	nwofsc "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

const (
	timeout  = 30 * time.Second
	interval = 1 * time.Second
)

var _ = Describe("EndToEnd", func() {
	Describe("IOU Life Cycle", Label(nwofsc.WebSocket), func() {
		s := newTestSuite(func() []api.Topology { return iou.Topology(nwofsc.WebSocket, integration.NoReplication) })
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)

		It("rejects an IOU without the approver the namespace policy requires, then creates and updates one", s.TestSucceeded)
	})

	// The peers, users and FSC nodes of Org1-Org3, the Admins that create the
	// namespace with fxconfig included, sign and authenticate TLS with ML-DSA-65.
	// The committer verifies ML-DSA endorsements against the MSP-rule iou
	// namespace policy, and its sidecar serves an ML-DSA TLS certificate.
	Describe("IOU Life Cycle with ML-DSA identities", Label(nwofsc.WebSocket), func() {
		s := newTestSuite(func() []api.Topology {
			return withPublicKeyAlgorithm("mldsa65", iou.Topology(nwofsc.WebSocket, integration.NoReplication))
		})
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)

		It("rejects an IOU without the approver the namespace policy requires, then creates and updates one", s.TestSucceeded)
	})
})

// withPublicKeyAlgorithm sets alg as signing and TLS key algorithm, for CAs
// and members alike, on the application organizations Org1-Org3 of the
// Chaguar topology in topologies and returns topologies.
func withPublicKeyAlgorithm(alg string, topologies []api.Topology) []api.Topology {
	for _, t := range topologies {
		if ct, ok := t.(*nwochaguar.Topology); ok {
			for _, org := range ct.Organizations {
				if slices.Contains([]string{"Org1", "Org2", "Org3"}, org.Name) {
					org.PublicKeyAlgorithm = alg
					org.TLSPublicKeyAlgorithm = alg
				}
			}
		}
	}
	return topologies
}

type TestSuite struct {
	*integration.TestSuite
}

// newTestSuite builds the topologies on every Setup, so no run reuses objects a
// previous one mutated.
func newTestSuite(topologies func() []api.Topology) *TestSuite {
	return &TestSuite{integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(integration.IOUPort.StartPortForNode(), "", topologies()...)
		if err != nil {
			return nil, err
		}

		ii.RegisterPlatformFactory(nwochaguar.NewPlatformFactory())

		ii.Generate()

		return ii, nil
	})}
}

func (s *TestSuite) TestSucceeded() {
	// Verify namespace is present with initial version (version 0)
	CheckNamespaceExists(s.II, "iou", 0)

	InitApprover(s.II, "approver1")
	InitApprover(s.II, "approver2")

	// create an IOU with approver2 - should fail because the EP requires approver1
	By("creating iou with approver2 should fail")
	_, err := CreateIOU(s.II, "", 10, "approver2")
	Expect(err).To(HaveOccurred())

	By("creating iou with approver1 should work")
	iouState, err := CreateIOU(s.II, "", 10, "approver1")
	Expect(err).NotTo(HaveOccurred())

	CheckState(s.II, "borrower", iouState, 10)
	CheckState(s.II, "lender", iouState, 10)

	// approver1, not approver2: the iou namespace policy is AND ('Org1MSP.member') and
	// Chaguar checks it against the transaction's own signature set, so an update
	// endorsed by borrower (Org2), lender (Org3) and approver2 (Org2) is rejected
	// ABORTED_SIGNATURE_INVALID. The create-with-approver2 assertion above documents this.
	By("updating the iou")
	UpdateIOU(s.II, iouState, 5, "approver1")
	CheckState(s.II, "borrower", iouState, 5)
	CheckState(s.II, "lender", iouState, 5)
}

func CheckNamespaceExists(ii *integration.Infrastructure, name string, version int) {
	fxPlatform := func(ii *integration.Infrastructure) *nwochaguar.Platform {
		for _, t := range ii.NWO.Platforms {
			if fx, ok := t.(*nwochaguar.Platform); ok {
				return fx
			}
		}
		return nil
	}

	exp := network.Namespace{Name: name, Version: version}

	// first we find out the Chaguar platform
	fx := fxPlatform(ii)
	Expect(fx).NotTo(BeNil())
	Eventually(fx.Network.TryListInstalledNames, timeout, interval).Should(ContainElements(exp), "namespace '%s' should be present with version %d after update", name, version)
}
