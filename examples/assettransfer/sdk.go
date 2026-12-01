/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package assettransfer

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	digutils "github.com/hyperledger-labs/fabric-smart-client/platform/common/utils/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

// FabricSDK is the Fabric SDK plus the Fabric network service provider the
// views look up on Fabric.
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
		digutils.Register[*core.FSNProvider](p.Container()),
	)
}
