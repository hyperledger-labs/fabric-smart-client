/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk installs the libp2p host on a node. A node lists Module after the view
// module: viewsdk.Compose(r, &viewsdk.Module{}, sdk.Module{}).
package sdk

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p"
)

// Module adds the libp2p host, which a node uses when fsc.p2p.type is libp2p. The libp2p host
// supports only an fsc.identity key in fsc.identity.key.file; use the websocket host for a key
// the KMS driver keeps elsewhere, such as in an HSM.
type Module struct{}

// Install provides the libp2p host into the view SDK's host providers.
func (Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Provide(hostProvider)
}

func hostProvider() viewsdk.HostProviderEntry {
	return viewsdk.HostProviderEntry{Provider: viewsdk.HostProvider{
		Type: libp2p.P2PCommunicationType,
		New: func(deps viewsdk.HostDeps) (commdriver.HostFactory, error) {
			if deps.IdentityKey != nil {
				// ponytail: the libp2p host reads fsc.identity.key.file; wrapping
				// IdentityKey as a libp2p crypto.PrivKey would lift this.
				return nil, errors.New("the libp2p host needs the fsc.identity key in fsc.identity.key.file: use the websocket host with a key the KMS driver keeps elsewhere, such as in an HSM")
			}
			deps.Endpoint.SetPublicKeyIDSynthesizer(libp2p.PKIDSynthesizer{})
			return libp2p.NewHostFactory(deps.Config, deps.Metrics), nil
		},
	}}
}
