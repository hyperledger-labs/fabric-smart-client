/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiendorsement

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

	// 3 orgs are needed so that the multiendorsement test can update the namespace
	// policy to require endorsements from Org1 and Org2 or Org3.
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3", "Org4")

	fabricTopology.SetNamespaceApproverOrgs("Org1")

	fabricTopology.AddNamespace(Namespace, topology.Signature("AND('Org1MSP.member')"))

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = commType
	fscTopology.SetLogging("grpc=error:fsc.platform.chaguar=debug:info", "")

	fscTopology.AddNodeByName("approver1").
		AddOptions(fabric.WithOrganization("Org1")).
		AddOptions(replicationOpts.For("approver1")...).
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	fscTopology.AddNodeByName("approver2").
		AddOptions(fabric.WithOrganization("Org2")).
		AddOptions(replicationOpts.For("approver2")...).
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	fscTopology.AddNodeByName("approver3").
		AddOptions(fabric.WithOrganization("Org3")).
		AddOptions(replicationOpts.For("approver3")...).
		RegisterResponder(&simpleviews.ApproveView{}, &simpleviews.CreateView{})

	fscTopology.AddNodeByName(CreatorNode).
		AddOptions(fabric.WithOrganization("Org4")).
		RegisterViewFactory("create", &simpleviews.CreateViewFactory{}).
		RegisterViewFactory("query", &simpleviews.QueryViewFactory{})

	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{
		fabricTopology,
		fscTopology,
	}
}
