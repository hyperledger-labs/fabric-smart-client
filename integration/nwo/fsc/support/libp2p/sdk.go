/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package libp2p installs the libp2p host on FSC nodes built by nwo. The rest of nwo does not
// link it, so only a topology that imports this package builds libp2p.
package libp2p

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	libp2psdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p/sdk"
)

// Module adds the libp2p host, which a node uses when fsc.p2p.type is libp2p. It goes on top
// of the view module: viewsdk.Compose(r, &viewsdk.Module{}, libp2p.Module{}). It installs
// the Module of the libp2p host module's sdk package.
type Module struct{}

// Install provides the libp2p host into the view SDK's host providers.
func (Module) Install(c *dig.Container, cfg driver.ConfigService) error {
	return libp2psdk.Module{}.Install(c, cfg)
}
