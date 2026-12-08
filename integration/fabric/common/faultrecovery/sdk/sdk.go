/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk holds the Fabric SDK of the nodes that process the faultrecovery namespace,
// views.Namespace.
package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/faultrecovery/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// Module sets the default channel's committer to process views.Namespace. A Fabric committer
// skips a transaction it has no record of unless one of its rules selects it, such as a
// namespace registered with ProcessNamespace. With this module on top of the view and Fabric
// modules a node commits every transaction of views.Namespace from its block, whether or not
// it took part in it:
//   - an endorser of the namespace commits a transaction whose block it processes before a
//     late responder handles the request, so the transaction ends Valid, not Busy;
//   - a node that lost its vault commits the transactions it replays.
//
// It also commits a transaction whose Busy record a node lost, so a spec that checks
// such a node does not run on it.
type Module struct{}

// Install provides nothing: the module only configures the Fabric module's committer.
func (Module) Install(*dig.Container, driver.ConfigService) error { return nil }

// Start registers the namespace. It runs before the Fabric module's PostStart starts
// delivery, so the first block delivered already sees it.
func (Module) Start(_ context.Context, c *dig.Container) error {
	return c.Invoke(func(nsp *fabric.NetworkServiceProvider) error {
		fns, err := nsp.FabricNetworkService("")
		if err != nil {
			return errors.WithMessage(err, "failed getting default network")
		}
		ch, err := fns.Channel("")
		if err != nil {
			return errors.WithMessage(err, "failed getting default channel")
		}
		return ch.Committer().ProcessNamespace(views.Namespace)
	})
}
