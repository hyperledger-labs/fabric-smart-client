/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mixedversion_test

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gexec"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/mixedversion"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

// previousRelease is the FSC release the specs run some nodes at: a module version, such
// as v0.31.0, or the absolute path of a checkout. The Makefile sets it to the latest
// release tag.
var previousRelease = os.Getenv("FSC_PREVIOUS_RELEASE")

// requirePreviousRelease checks that the previous release ships this suite. An older release
// lacks views or the SDK that its nodes run, or derives txIDs that the current tree refuses
// (see "Chaguar transaction IDs" in docs/upgrade/v0.30-to-v0.31.md). Such a release fails
// every spec, rather than once a node starts or a transaction is refused, and never passes
// as skipped.
func requirePreviousRelease() {
	Expect(previousRelease).NotTo(BeEmpty(), "set FSC_PREVIOUS_RELEASE")
	// The suite is at fabricx/mixedversion in v0.31.
	ok := false
	for _, pkg := range []string{"chaguar/mixedversion", "fabricx/mixedversion"} {
		has, err := fsc.ReleaseHasPackage(previousRelease, pkg)
		Expect(err).NotTo(HaveOccurred())
		ok = ok || has
	}
	Expect(ok).To(BeTrue(), "FSC release "+previousRelease+" predates the Chaguar mixed-version suite")
}

// newSuite returns a suite on the Chaguar IOU network whose nodes in previous run the previous
// release; the others run the current tree.
func newSuite(previous ...string) *integration.TestSuite {
	return integration.NewTestSuite(func() (*integration.Infrastructure, error) {
		ii, err := integration.New(integration.ChaguarMixedVersionPort.StartPortForNode(), "", mixedversion.Topology()...)
		if err != nil {
			return nil, err
		}
		ii.RegisterPlatformFactory(nwochaguar.NewPlatformFactory())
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
