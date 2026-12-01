/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package assettransfer

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	common "github.com/hyperledger-labs/fabric-smart-client/platform/common/sdk/dig"
	digutils "github.com/hyperledger-labs/fabric-smart-client/platform/common/utils/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	fabricx "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

// FabricSDK is the Fabric SDK plus the services the views look up on Fabric:
// the state vault and the Fabric network service provider.
type FabricSDK struct {
	*fabricsdk.SDK
}

// NewFabricSDK returns the asset transfer SDK on top of a fresh Fabric SDK.
func NewFabricSDK(registry services.Registry) *FabricSDK {
	return &FabricSDK{SDK: fabricsdk.NewSDK(registry)}
}

// Install installs the Fabric SDK, then registers the views' services.
func (p *FabricSDK) Install() error {
	if err := p.SDK.Install(); err != nil {
		return err
	}
	return errors.Join(
		digutils.Register[state.VaultService](p.Container()),
		digutils.Register[*core.FSNProvider](p.Container()),
	)
}

// FabricXSDK is the fabricx SDK plus the state vault the views look up on
// Chaguar.
type FabricXSDK struct {
	common.SDK
}

// NewFabricXSDK returns the asset transfer SDK on top of a fresh fabricx SDK.
func NewFabricXSDK(registry services.Registry) *FabricXSDK {
	return &FabricXSDK{SDK: fabricx.NewSDK(registry)}
}

// Install installs the fabricx SDK, then registers the state vault.
func (p *FabricXSDK) Install() error {
	if err := p.SDK.Install(); err != nil {
		return err
	}
	return digutils.Register[state.VaultService](p.Container())
}
