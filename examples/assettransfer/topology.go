/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package assettransfer is the secured asset transfer, as a Fabric chaincode
// and as FSC views on Fabric and Chaguar. See README.md for a walkthrough.
package assettransfer

import (
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/ccviews"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// ChaincodeTopology returns a Fabric network whose two organizations run the
// asset transfer chaincode, and one FSC client node per organization, alice
// (Org1) and bob (Org2), whose views invoke it.
func ChaincodeTopology() []api.Topology {
	fabricTopology := fabric.NewDefaultTopology()
	fabricTopology.EnableNodeOUs()
	fabricTopology.AddOrganizationsByMapping(map[string][]string{
		"Org1": {"org1_peer"},
		"Org2": {"org2_peer"},
	})
	// The chaincode runs as a service, from the image `make chaincode-images`
	// builds. Either organization can endorse; the chaincode then sets a
	// state-based endorsement policy on each asset.
	fabricTopology.AddNamespace(ccviews.Chaincode,
		topology.Signature(`OR ('Org1MSP.member','Org2MSP.member')`),
		topology.WithContainerImage("fsc-cc/atsachaincode:latest"),
		topology.WithPeers("org1_peer", "org2_peer"),
	)

	fscTopology := fsc.NewTopology()
	for _, n := range []struct{ name, org string }{{"alice", "Org1"}, {"bob", "Org2"}} {
		fscTopology.AddNodeByName(n.name).
			AddOptions(fabric.WithOrganization(n.org), fabric.WithClientRole(), fabric.WithDefaultSqlitePersistence()).
			RegisterViewFactory("CreateAsset", &ccviews.CreateAssetViewFactory{}).
			RegisterViewFactory("ReadAsset", &ccviews.ReadAssetViewFactory{}).
			RegisterViewFactory("ReadAssetPrivateProperties", &ccviews.ReadAssetPrivatePropertiesViewFactory{}).
			RegisterViewFactory("ChangePublicDescription", &ccviews.ChangePublicDescriptionViewFactory{}).
			RegisterViewFactory("AgreeToSell", &ccviews.AgreeToSellViewFactory{}).
			RegisterViewFactory("AgreeToBuy", &ccviews.AgreeToBuyViewFactory{}).
			RegisterViewFactory("Transfer", &ccviews.TransferViewFactory{})
	}
	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{})

	return []api.Topology{fabricTopology, fscTopology}
}

// FabricTopology returns a Fabric network where Org1, the approver's
// organization, alone endorses the namespace, and the four FSC nodes of the
// view version. replicationOpts sets each node's replicas and persistence.
func FabricTopology(replicationOpts *integration.ReplicationOptions) []api.Topology {
	fabricTopology := fabric.NewDefaultTopology()
	// alice and bob sign with anonymous (idemix) identities.
	fabricTopology.EnableIdemix()
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	// The business rules live in the views. The state-query chaincode creates
	// the namespace and certifies the inputs the views add with
	// state.WithCertification: its endorsement vouches for a state's
	// committed value.
	fabricTopology.AddNamespace(states.Namespace, topology.Unanimity("Org1"),
		topology.WithLegacyChaincode(topology.StateQueryChaincodePath),
		topology.WithCtor(`{"Args":["init"]}`))

	fscTopology := fsc.NewTopology()
	addViewNodes(fscTopology, replicationOpts)
	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{})

	return []api.Topology{fabricTopology, fscTopology}
}

// ChaguarTopology returns a Chaguar network with the namespace policy and the
// four FSC nodes of FabricTopology. Chaguar runs no chaincode, so the
// namespace needs none.
func ChaguarTopology() []api.Topology {
	fabricTopology := nwochaguar.NewDefaultTopology()
	fabricTopology.EnableIdemix()
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	fabricTopology.AddNamespace(states.Namespace, topology.Unanimity("Org1"))

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = fsc.WebSocket
	fscTopology.SetLogging("grpc=error:fsc.platform.chaguar=debug:info", "")
	addViewNodes(fscTopology, integration.NoReplication)
	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{fabricTopology, fscTopology}
}

// addViewNodes adds the FSC nodes of the view version: the approver (Org1)
// checks and endorses every transaction, the issuer (Org3) creates assets,
// and alice and bob (Org2, anonymous) own, sell and buy them.
func addViewNodes(fscTopology *fsc.Topology, replicationOpts *integration.ReplicationOptions) {
	fscTopology.AddNodeByName("approver").
		AddOptions(fabric.WithOrganization("Org1")).
		AddOptions(replicationOpts.For("approver")...).
		RegisterResponder(&views.ApproverView{}, &views.IssueView{}).
		RegisterResponder(&views.ApproverView{}, &views.AgreeToSellView{}).
		RegisterResponder(&views.ApproverView{}, &views.AgreeToBuyView{}).
		RegisterResponder(&views.ApproverView{}, &views.TransferView{}).
		RegisterViewFactory("finality", &views.FinalityViewFactory{})

	fscTopology.AddNodeByName("issuer").
		AddOptions(fabric.WithOrganization("Org3")).
		AddOptions(replicationOpts.For("issuer")...).
		RegisterViewFactory("issue", &views.IssueViewFactory{}).
		RegisterViewFactory("finality", &views.FinalityViewFactory{})

	for _, name := range []string{"alice", "bob"} {
		fscTopology.AddNodeByName(name).
			AddOptions(fabric.WithOrganization("Org2"), fabric.WithAnonymousIdentity()).
			AddOptions(replicationOpts.For(name)...).
			RegisterViewFactory("transfer", &views.TransferViewFactory{}).
			RegisterViewFactory("agreeToSell", &views.AgreeToSellViewFactory{}).
			RegisterViewFactory("agreeToBuy", &views.AgreeToBuyViewFactory{}).
			RegisterViewFactory("readAsset", &views.ReadAssetViewFactory{}).
			RegisterResponder(&views.AcceptAssetView{}, &views.IssueView{}).
			RegisterResponder(&views.TransferResponderView{}, &views.TransferView{}).
			RegisterViewFactory("finality", &views.FinalityViewFactory{})
	}
}
