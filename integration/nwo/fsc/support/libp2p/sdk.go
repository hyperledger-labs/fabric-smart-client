/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package libp2p installs the libp2p host on FSC nodes built by nwo. The rest of nwo does not
// link it, so only a topology that imports this package builds libp2p.
package libp2p

import (
	"strings"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/provider"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// SDK is the view SDK with the libp2p Module on top.
type SDK struct {
	fscsdk.SDK
}

// NewSDK returns the libp2p module on top of the view SDK.
func NewSDK(registry services.Registry) *SDK {
	return NewFrom(viewsdk.NewSDK(registry))
}

// NewFrom returns the libp2p module on top of parent, which must include the view module.
func NewFrom(parent fscsdk.SDK) *SDK {
	return &SDK{SDK: fscsdk.Wrap(parent, Module{})}
}

// Module makes a node use the libp2p host when fsc.p2p.type is libp2p, and the default host
// provider otherwise.
type Module struct{}

// Install decorates the host provider with CustomHostProvider.
func (Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Decorate(CustomHostProvider)
}

// CustomHostProvider extends the default host provider with libp2p support.
func CustomHostProvider(config driver.ConfigService, endpointService *endpoint.Service, metricsProvider metrics.Provider, tracerProvider tracing.Provider) (host.GeneratorProvider, error) {
	p2pCommType := strings.ToLower(config.GetString("fsc.p2p.type"))
	switch p2pCommType {
	case libp2p.P2PCommunicationType:
		if err := endpointService.AddPublicKeyExtractor(&comm.PKExtractor{}); err != nil {
			return nil, err
		}
		endpointService.SetPublicKeyIDSynthesizer(&libp2p.PKIDSynthesizer{})
		return libp2p.NewHostGeneratorProvider(libp2p.NewConfig(config), metricsProvider), nil
	default:
		return provider.NewHostProvider(config, endpointService, metricsProvider, tracerProvider)
	}
}
