/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package runtimeconfig

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Module registers the *fns.FSNProvider, which the injection view needs to call AddNetwork.
// The Fabric module only provides it to the container, and registers the
// *fabric.NetworkServiceProvider that wraps it.
type Module struct{}

func (Module) Install(*dig.Container, driver.ConfigService) error { return nil }

func (Module) Init(_ context.Context, c *dig.Container) error {
	return viewsdk.Register[*fns.FSNProvider](c)
}
