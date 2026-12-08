/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package mixedversion runs FSC nodes of the previous release next to nodes of the current
// tree on a Chaguar network.
package mixedversion

import (
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou/views"
	cviews "github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Topology returns the Chaguar IOU network on WebSocket: Org1, Org2 and Org3, the namespace
// iou endorsed by Org1, and the FSC nodes approver1 (Org1), approver2 (Org2), borrower (Org2)
// and lender (Org3).
//
// It is a copy of iou.Topology of integration/chaguar/common/iou, not a call to it. The nodes
// of the previous release are built from this topology's generated main against that release,
// so it registers only views and SDKs that exist at the previous release: the IOU views of
// integration/fabric/common/iou/views, the finality view of integration/fabric/common/views
// and the view, Fabric and Chaguar modules. A view or module added later to the shared
// topology would break their build.
func Topology() []api.Topology {
	fabricTopology := nwochaguar.NewDefaultTopology()
	// A v0.31 node knows the Chaguar driver only as fabricx, and every node reads the same
	// generated core.yaml; the current tree reads fabricx as a deprecated alias of chaguar.
	// Drop this once v0.32 is the previous release.
	fabricTopology.Driver = "fabricx"
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	fabricTopology.AddNamespace("iou", topology.Unanimity("Org1"))

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = fsc.WebSocket
	fscTopology.SetLogging("grpc=error:info", "")

	fscTopology.AddNodeByName("approver1").
		AddOptions(fabric.WithOrganization("Org1")).
		RegisterResponder(&views.ApproverView{}, &views.CreateIOUView{}).
		RegisterResponder(&views.ApproverView{}, &views.UpdateIOUView{}).
		RegisterViewFactory("init", &views.ApproverInitViewFactory{})
	fscTopology.AddNodeByName("approver2").
		AddOptions(fabric.WithOrganization("Org2")).
		RegisterResponder(&views.ApproverView{}, &views.CreateIOUView{}).
		RegisterResponder(&views.ApproverView{}, &views.UpdateIOUView{}).
		RegisterViewFactory("init", &views.ApproverInitViewFactory{})
	fscTopology.AddNodeByName("borrower").
		AddOptions(fabric.WithOrganization("Org2")).
		RegisterViewFactory("create", &views.CreateIOUViewFactory{}).
		RegisterViewFactory("update", &views.UpdateIOUViewFactory{}).
		RegisterViewFactory("query", &views.QueryViewFactory{})
	fscTopology.AddNodeByName("lender").
		AddOptions(fabric.WithOrganization("Org3")).
		RegisterResponder(&views.CreateIOUResponderView{}, &views.CreateIOUView{}).
		RegisterResponder(&views.UpdateIOUResponderView{}, &views.UpdateIOUView{}).
		RegisterViewFactory("finality", &cviews.FinalityViewFactory{}).
		RegisterViewFactory("query", &views.QueryViewFactory{})

	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{fabricTopology, fscTopology}
}
