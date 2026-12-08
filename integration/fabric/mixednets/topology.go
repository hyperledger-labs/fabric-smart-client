/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mixednets

import (
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/twonets/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Topology is a Fabric network fab and a Chaguar network fx, with FSC nodes alice
// and bob on both. Both networks use the same channel name, alice's default network
// is fab and bob's is fx, so each node receives transactions for its non-default
// network of the other platform.
func Topology() []api.Topology {
	fab := fabric.NewTopologyWithName("fab").SetDefault()
	fab.AddOrganizationsByName("Org1", "Org2")
	fab.SetNamespaceApproverOrgs("Org1")
	fab.AddNamespace("ns1", topology.Unanimity("Org1"))

	fx := nwochaguar.NewTopologyWithName("fx")
	fx.AddOrganizationsByName("Org1")
	fx.SetNamespaceApproverOrgs("Org1")
	fx.AddNamespace("ns2", topology.Unanimity("Org1"))

	fscTopology := fsc.NewTopology()
	// The outage spec reads alice's connection states from /metrics.
	fscTopology.EnablePrometheusMetrics()
	for node, defaultNetwork := range map[string]string{"alice": "fab", "bob": "fx"} {
		fscTopology.AddNodeByName(node).
			AddOptions(
				fabric.WithNetworkOrganization("fab", "Org1"),
				fabric.WithNetworkOrganization("fx", "Org1"),
				fabric.WithDefaultNetwork(defaultNetwork)).
			RegisterViewFactory("endorse", &views.EndorseFactory{}).
			RegisterViewFactory("status", &views.StatusFactory{}).
			RegisterResponder(&views.Approve{}, &views.Endorse{})
	}
	// The Fabric and Chaguar modules install both drivers, so one node serves both networks.
	fscTopology.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{fab, fx, fscTopology}
}
