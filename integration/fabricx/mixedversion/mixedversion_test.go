/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mixedversion_test

import (
	"context"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gexec"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabricx/mixedversion"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	nwofabricx "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabricx"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

// previousRelease is the FSC release the specs run some nodes at: a module version, such
// as v0.30.0, or the absolute path of a checkout. The Makefile sets it to the latest
// release tag.
var previousRelease = os.Getenv("FSC_PREVIOUS_RELEASE")

// requirePreviousRelease checks that the previous release has the Chaguar IOU topology's
// views and SDK, because the nodes of that release run its copy of them. A release that lacks
// them fails every spec, rather than with a build error once a node starts, and never passes
// as skipped.
func requirePreviousRelease() {
	Expect(previousRelease).NotTo(BeEmpty(), "set FSC_PREVIOUS_RELEASE")
	ok, err := fsc.ReleaseHasPackage(previousRelease, "fabricx/common/iou")
	Expect(err).NotTo(HaveOccurred())
	Expect(ok).To(BeTrue(), "FSC release "+previousRelease+" lacks the Chaguar IOU views")
}

// newSuite returns a suite on the Chaguar IOU network whose nodes in previous run the previous
// release; the others run the current tree.
func newSuite(previous ...string) *integration.TestSuite {
	return integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(integration.FabricXMixedVersionPort.StartPortForNode(), "", mixedversion.Topology()...)
		if err != nil {
			return nil, err
		}
		ii.RegisterPlatformFactory(nwofabricx.NewPlatformFactory())
		ii.Generate()
		for _, id := range previous {
			ii.FscPlatform.SetRelease(id, previousRelease)
		}
		return ii, nil
	})
}

var _ = Describe("Mixed versions", Label(fsc.WebSocket), func() {
	BeforeEach(requirePreviousRelease)

	Describe("approvers on the previous release", func() {
		s := newSuite("approver1", "approver2")
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)

		It("endorse for a borrower and a lender on the current tree", func() {
			initApprovers(s.II)
			createAndUpdate(s.II)
			expectPeer(s.II, "borrower", "approver1")
		})
	})

	Describe("a borrower and a lender on the previous release", func() {
		s := newSuite("borrower", "lender")
		BeforeEach(s.Setup)
		AfterEach(s.TearDown)

		It("get endorsements from approvers on the current tree", func() {
			initApprovers(s.II)

			// A release older than v0.31, which ships this suite, derives the txID of a
			// transaction an X.509 identity creates in a way the approvers of the current
			// tree refuse (see "Chaguar transaction IDs" in docs/upgrade/v0.30-to-v0.31.md).
			// Delete this branch once v0.31 is the oldest previous release.
			current, err := fsc.ReleaseHasPackage(previousRelease, "fabricx/mixedversion")
			Expect(err).NotTo(HaveOccurred())
			if !current {
				_, err := s.II.Client("borrower").CallView(context.Background(), "create", common.JSONMarshall(&views.Create{
					Amount:   10,
					Lender:   s.II.Identity("lender"),
					Approver: s.II.Identity("approver1"),
				}))
				Expect(err).To(MatchError(ContainSubstring("txID is not derived from nonce and creator")))
				return
			}

			createAndUpdate(s.II)
			expectPeer(s.II, "approver1", "borrower")
		})
	})
})

func initApprovers(ii *integration.Infrastructure) {
	iou.InitApprover(ii, "approver1")
	iou.InitApprover(ii, "approver2")
}

// createAndUpdate creates an IOU of 10 that approver1 endorses, checks it on the borrower and
// the lender, updates it to 5 and checks it again.
func createAndUpdate(ii *integration.Infrastructure) {
	state := iou.CreateIOU(ii, "", 10, "approver1")
	iou.CheckState(ii, "borrower", state, 10)
	iou.CheckState(ii, "lender", state, 10)
	iou.UpdateIOU(ii, state, 5, "approver1")
	iou.CheckState(ii, "borrower", state, 5)
	iou.CheckState(ii, "lender", state, 5)
}

// expectPeer checks that `node peers --check` on node exits 0 and lists peer.
func expectPeer(ii *integration.Infrastructure, node, peer string) {
	session := ii.RunFSCNodeCommand(node, "node", "peers", "--check")
	ExpectWithOffset(1, session).To(gexec.Exit(0), string(session.Err.Contents()))
	ExpectWithOffset(1, string(session.Out.Contents())).To(ContainSubstring("peer [" + peer + "]"))
}
