/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package deployment

import (
	"github.com/hyperledger-labs/fabric-smart-client/integration"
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

func Topology(commType fsc.P2PCommunicationType, replicationOpts *integration.ReplicationOptions) []api.Topology {
	fabricTopology := nwochaguar.NewDefaultTopology()
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	fabricTopology.AddNamespace(Namespace, topology.Unanimity("Org1"))

	fabricTopology.
		WithOrdererEnv("SC_ORDERER_BLOCK_SIZE", "10").
		WithOrdererEnv("SC_ORDERER_BLOCK_TIMEOUT", "1s")

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = commType
	fscTopology.SetLogging("grpc=error:fsc.platform.chaguar=debug:info", "")

	// Add the approver FSC node.
	fscTopology.AddNodeByName("approver1").
		// This option equips the approver's FSC node with an identity belonging to Org1.
		// Therefore, the approver is an endorser of the Fabric namespace we defined above.
		AddOptions(fabric.WithOrganization("Org1")).
		AddOptions(replicationOpts.For("approver1")...).
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	// Add another approver as well
	fscTopology.AddNodeByName("approver2").
		// This option equips the approver's FSC node with an identity belonging to Org1.
		// Therefore, the approver is an endorser of the Fabric namespace we defined above.
		AddOptions(fabric.WithOrganization("Org2")).
		AddOptions(replicationOpts.For("approver2")...).
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	fscTopology.AddNodeByName(CreatorNode).
		AddOptions(fabric.WithOrganization("Org3")).
		// simple logic
		RegisterViewFactory("create", &simpleviews.CreateViewFactory{}).
		RegisterViewFactory("query", &simpleviews.QueryViewFactory{})

	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{
		fabricTopology,
		fscTopology,
	}
}
