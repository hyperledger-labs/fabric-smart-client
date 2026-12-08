/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package signedpingpong holds the topology and the integration suite of the signed ping pong
// demo: two FSC nodes, without a ledger, that sign their messages and verify each other's with
// the identities behind the session. The views are in package views; README.md walks through
// them.
package signedpingpong

import (
	"github.com/hyperledger-labs/fabric-smart-client/examples/signedpingpong/views"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Topology returns the network: alice, who runs the initiator as view signedInit, and bob, who
// responds to it.
func Topology() []api.Topology {
	topology := fsc.NewTopology()

	topology.AddNodeByName("alice").
		RegisterViewFactory("signedInit", &views.AliceInitiatorViewFactory{}).
		AddOptions(fsc.WithAlias("alice"))

	topology.AddNodeByName("bob").
		RegisterResponder(&views.BobResponder{}, &views.AliceInitiator{}).
		AddOptions(fsc.WithAlias("bob"))

	topology.AddModules(&viewsdk.Module{})

	return []api.Topology{topology}
}
