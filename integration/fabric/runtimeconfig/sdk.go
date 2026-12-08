/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package runtimeconfig

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Module registers the *core.FSNProvider, which the injection view needs to call AddNetwork,
// instead of the driver.FabricNetworkServiceProvider interface the Fabric module registers.
type Module struct{}

func (Module) Install(*dig.Container, driver.ConfigService) error { return nil }

func (Module) Init(_ context.Context, c *dig.Container) error {
	return viewsdk.Register[*core.FSNProvider](c)
}
