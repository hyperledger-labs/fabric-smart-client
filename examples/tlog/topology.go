/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package tlog is a transparency log run by three orgs on Chaguar, written as
// FSC views.
package tlog

import (
	"github.com/hyperledger-labs/fabric-smart-client/examples/tlog/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Topology returns a Chaguar network with one log node per org, org1..org3.
// Every log transaction needs the endorsement of all three orgs.
func Topology(commType fsc.P2PCommunicationType) []api.Topology {
	fabricTopology := nwochaguar.NewDefaultTopology()
	fabricTopology.AddOrganizationsByName("Org1", "Org2", "Org3")
	fabricTopology.SetNamespaceApproverOrgs("Org1")
	fabricTopology.AddNamespace(views.Namespace, topology.Unanimity("Org1", "Org2", "Org3"))

	fscTopology := fsc.NewTopology()
	fscTopology.P2PCommunicationType = commType
	fscTopology.SetLogging("grpc=error:info", "")

	for _, n := range []struct{ node, org string }{{"org1", "Org1"}, {"org2", "Org2"}, {"org3", "Org3"}} {
		node := fscTopology.AddNodeByName(n.node).
			AddOptions(fabric.WithOrganization(n.org)).
			RegisterViewFactory("init", &views.InitViewFactory{}).
			RegisterProtocolResponder(&views.LogResponderView{}, &views.LogView{}).
			RegisterResponder(&views.CosignResponderView{}, &views.CosignView{})
		if n.node == "org3" {
			// org3 is the demo's misbehaving org: its log, get and
			// checkpoint views lie when the cheat view tells them to.
			node.RegisterViewFactory("cheat", &views.CheatViewFactory{}).
				RegisterViewFactory("log", &views.CheatingLogViewFactory{}).
				RegisterViewFactory("get", &views.CheatingGetViewFactory{}).
				RegisterViewFactory("checkpoint", &views.CheatingCheckpointViewFactory{})
			continue
		}
		node.RegisterViewFactory("log", &views.LogViewFactory{}).
			RegisterViewFactory("get", &views.GetViewFactory{}).
			RegisterViewFactory("checkpoint", &views.CheckpointViewFactory{})
	}

	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{}, &Module{})

	return []api.Topology{fabricTopology, fscTopology}
}
