/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package simple

import (
	simpleviews "github.com/hyperledger-labs/fabric-smart-client/integration/chaguar/common/simple/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

const (
	ApproverNode = "approver"
	CreatorNode  = "creator"
	Namespace    = "simple"
)

func Topology(commType fsc.P2PCommunicationType) []api.Topology {
	fabricTopology := nwochaguar.NewDefaultTopology()
	fabricTopology.AddOrganizationsByName("Org1")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	fabricTopology.AddNamespace(Namespace, topology.Unanimity("Org1"))

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = commType
	fscTopology.SetLogging("grpc=error:fsc.platform.chaguar=debug:info", "")

	fscTopology.AddNodeByName(ApproverNode).
		AddOptions(fabric.WithOrganization("Org1")).
		// simple approval
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	fscTopology.AddNodeByName(CreatorNode).
		AddOptions(fabric.WithOrganization("Org1")).
		// simple logic
		RegisterViewFactory("create", &simpleviews.CreateViewFactory{}).
		RegisterViewFactory("query", &simpleviews.QueryViewFactory{}).
		RegisterViewFactory("namespacePolicies", &simpleviews.NamespacePoliciesViewFactory{})

	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{
		fabricTopology,
		fscTopology,
	}
}
