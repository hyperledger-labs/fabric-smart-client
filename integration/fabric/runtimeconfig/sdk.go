/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package runtimeconfig

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

// SDK is the Fabric SDK with Module on top.
type SDK struct {
	sdk.SDK
}

func NewSDK(registry services.Registry) *SDK {
	return &SDK{SDK: sdk.Wrap(fabricsdk.NewSDK(registry), Module{})}
}

// Module registers the *core.FSNProvider, which the injection view needs to call AddNetwork,
// instead of the driver.FabricNetworkServiceProvider interface the Fabric module registers.
type Module struct{}

func (Module) Install(*dig.Container, driver.ConfigService) error { return nil }

func (Module) Init(c *dig.Container) error {
	return viewsdk.Register[*core.FSNProvider](c)
}
