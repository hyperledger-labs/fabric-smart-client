/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package libp2p installs the libp2p host on FSC nodes built by nwo. The rest of nwo does not
// link it, so only a topology that imports this package builds libp2p.
package libp2p

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	host "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// Module adds the libp2p host, which a node uses when fsc.p2p.type is libp2p. It goes on top
// of the view module: viewsdk.Compose(r, &viewsdk.Module{}, libp2p.Module{}).
type Module struct{}

// Install provides the libp2p host into the view SDK's host providers.
func (Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Provide(HostProvider)
}

// HostProvider is the view SDK's host provider entry of the libp2p host.
func HostProvider() viewsdk.HostProviderEntry {
	return viewsdk.HostProviderEntry{Provider: viewsdk.HostProvider{
		Type: libp2p.P2PCommunicationType,
		New: func(config driver.ConfigService, endpointService *endpoint.Service, metricsProvider metrics.Provider, _ tracing.Provider) (host.GeneratorProvider, error) {
			if err := endpointService.AddPublicKeyExtractor(&comm.PKExtractor{}); err != nil {
				return nil, err
			}
			endpointService.SetPublicKeyIDSynthesizer(&libp2p.PKIDSynthesizer{})
			return libp2p.NewHostGeneratorProvider(libp2p.NewConfig(config), metricsProvider), nil
		},
	}}
}
