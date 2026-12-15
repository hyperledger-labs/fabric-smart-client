/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fns

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// provider is the default Provider implementation. It keeps a reference to the shared
// configService and builds a config.Service on demand for whichever network is requested.
type provider struct {
	configService vdriver.ConfigService
}

// ConfigService is the per-network configuration surface exposed by the Fabric driver:
// config.Network plus MSP- and resolver-related accessors.
type ConfigService interface {
	config.Network
	Resolvers() ([]config.Resolver, error)
	MSPCacheSize() int
	DefaultMSP() string
	MSPs() ([]config.MSP, error)
}

// Provider hands out a ConfigService scoped to a given Fabric network name.
type Provider interface {
	GetConfig(network string) (ConfigService, error)
}

// NewProvider builds a Provider backed by configService.
func NewProvider(configService DynamicConfigService) Provider {
	return &provider{configService: configService}
}

// GetConfig returns the ConfigService for the given Fabric network name.
func (p *provider) GetConfig(network string) (ConfigService, error) {
	return config.NewService(p.configService, network)
}
