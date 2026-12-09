/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tlog

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/examples/tlog/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Module adds the node's LogService, which the tlog views look up next to the state vault. It
// goes on top of the view, Fabric and Chaguar modules.
type Module struct{}

// Install provides the LogService.
func (*Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return errors.Wrap(c.Provide(func() *views.LogService { return &views.LogService{} }), "failed providing the log service")
}

// Init registers the LogService.
func (*Module) Init(_ context.Context, c *dig.Container) error {
	return viewsdk.Register[*views.LogService](c)
}
