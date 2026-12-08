/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the Chaguar platform's SDK: [Module] wires the Chaguar platform driver,
// and [SDK] wraps it around an SDK that includes the Fabric module.
package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/config"
	queryserviceimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/queryservice"
	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/finality"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// SDK is the Chaguar platform's SDK: the Chaguar Module on top of the SDK it is built from,
// typically the Fabric SDK.
type SDK struct {
	vdriver.SDK
}

// NewSDK builds a Chaguar SDK on top of a fresh Fabric SDK for the given driver.Registry.
func NewSDK(registry vdriver.Registry) *SDK {
	return NewFrom(sdk.NewSDK(registry))
}

// NewFrom builds a Chaguar SDK on top of parent, which must include the Fabric module.
func NewFrom(parent vdriver.SDK) *SDK {
	return &SDK{SDK: viewsdk.Wrap(parent, &Module{})}
}

// FabricEnabled reports whether the `fabric.enabled` configuration key is set.
func (p *SDK) FabricEnabled() bool {
	return p.ConfigService().GetBool("fabric.enabled")
}

// Module extends the Fabric module with the Chaguar platform driver. With `fabric.enabled` off
// it provides nothing and every phase does nothing.
type Module struct {
	enabled bool
}

var (
	_ vdriver.Initializer = (*Module)(nil)
	_ vdriver.Starter     = (*Module)(nil)
)

// Install provides the Chaguar driver and its services if `fabric.enabled` is set.
func (m *Module) Install(c *dig.Container, cfg vdriver.ConfigService) error {
	m.enabled = cfg.GetBool("fabric.enabled")
	if !m.enabled {
		return nil
	}
	err := errors.Join(
		// Register the new fabricx platform driver
		c.Provide(newDriver, dig.Group("fabric-platform-drivers")),
		c.Provide(newChannelProvider, dig.As(new(channelProvider))),
		c.Provide(config.NewProvider, dig.As(
			new(config.ServiceConfigProvider),
			new(finalityimpl.ServiceConfigProvider),
			new(queryserviceimpl.ServiceConfigProvider),
		)),
		c.Provide(config.NewClientProvider, dig.As(
			new(ledger.GRPCClientProvider),
			new(queryservice.GRPCClientProvider),
			new(finalityimpl.GRPCClientProvider),
		)),
		c.Provide(ledger.NewProvider),
		c.Provide(finalityimpl.NewListenerManagerProvider),
		c.Provide(viewsdk.Identity[*finalityimpl.Provider](), dig.As(new(finality.ListenerManagerProvider))),
		c.Provide(queryserviceimpl.NewProvider, dig.As(new(queryservice.Provider))),
		// On Chaguar the committer QueryService serves authoritative reads, so state
		// inputs are certified by trusting the vault's committed read rather than by
		// chaincode endorsement. Provide the trusted-read certifier as the state
		// Certifier; state.NewTransaction snapshots it onto each namespace.
		c.Provide(func() state.Certifier { return &state.TrustedReadCertifier{} }),
	)
	return err
}

// Init registers the services that views look up in the registry.
func (m *Module) Init(c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	// Backward compatibility with SP
	return errors.Join(
		viewsdk.Register[finality.ListenerManagerProvider](c),
		viewsdk.Register[queryservice.Provider](c),
		viewsdk.Register[*ledger.Provider](c),
		viewsdk.Register[state.Certifier](c),
	)
}

// Start wires the finality listener manager provider with the node context, which is cancelled
// when the node stops. It runs before the Fabric module's Start, which opens the networks.
func (m *Module) Start(ctx context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	return c.Invoke(func(p *finalityimpl.Provider) { p.Initialize(ctx) })
}
