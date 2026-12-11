/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fns

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// provider is the default Provider implementation. It keeps a reference to the shared
// configService and to the default network name resolved at construction time, and builds a
// config.Service on demand for whichever network is requested.
type provider struct {
	configService vdriver.ConfigService
	defaultName   string
}

// ConfigService is the per-network configuration surface exposed by the generic Fabric driver:
// the view driver.ConfigService plus MSP- and resolver-related accessors.
type ConfigService interface {
	driver.ConfigService
	Resolvers() ([]config.Resolver, error)
	MSPCacheSize() int
	DefaultMSP() string
	MSPs() ([]config.MSP, error)
}

// Provider hands out a ConfigService scoped to a given Fabric network name.
type Provider interface {
	GetConfig(network string) (ConfigService, error)
}

// NewProvider builds a Provider backed by config, resolving the default network name once at
// construction time via a *Config built from the same config.
func NewProvider(configService DynamicConfigService) (Provider, error) {
	c, err := NewConfig(configService)
	if err != nil {
		return nil, errors.New("failed to create config provider")
	}
	return &provider{
		defaultName:   c.DefaultName(),
		configService: configService,
	}, nil
}

// GetConfig returns the ConfigService for the given Fabric network name.
func (p *provider) GetConfig(network string) (ConfigService, error) {
	return config.NewService(p.configService, network, p.defaultName == network)
}
