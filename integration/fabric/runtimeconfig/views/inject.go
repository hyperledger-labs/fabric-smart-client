/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// InjectNetwork carries the raw Fabric network configuration to inject at runtime into an FSC
// node that was started with Topology.MinimalFSCFabricConfig enabled (i.e. its core.yaml only
// contains `fabric:\n  enabled: true`).
type InjectNetwork struct {
	// Raw is the full `fabric:`-rooted extension YAML, as produced by
	// network.Network.RenderFSCFabricExtension.
	Raw []byte
	// Network is the name of the Fabric network described by Raw.
	Network string
}

// InjectNetworkView adds a Fabric network to the local, already-running FSC node at runtime.
// FSNProvider.AddNetwork starts it as the node starts the networks known at boot: it installs
// the network's default RWSet processor, opens its channels under the view's context, and
// starts their committer and delivery services under the node's context.
type InjectNetworkView struct {
	InjectNetwork
}

func (v *InjectNetworkView) Call(viewCtx view.Context) (any, error) {
	provider, err := core.GetFabricNetworkServiceProvider(viewCtx)
	assert.NoError(err, "failed getting fabric network service provider")
	fsnProvider, ok := provider.(*core.FSNProvider)
	assert.True(ok, "expected *core.FSNProvider")

	assert.NoError(fsnProvider.AddNetwork(viewCtx.Context(), v.Raw), "failed adding network [%s]", v.Network)
	return "OK", nil
}

type InjectNetworkViewFactory struct{}

func (*InjectNetworkViewFactory) NewView(in []byte) (view.View, error) {
	v := &InjectNetworkView{}
	assert.NoError(json.Unmarshal(in, &v.InjectNetwork))
	return v, nil
}
