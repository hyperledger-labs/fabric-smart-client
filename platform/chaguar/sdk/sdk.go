/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the Chaguar platform's SDK: [Module] wires the Chaguar platform driver. A
// node composes it on top of the view and Fabric modules:
// viewsdk.Compose(r, &viewsdk.Module{}, &fabricsdk.Module{}, &Module{}).
package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/config"
	queryserviceimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/queryservice"
	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/finality"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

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
		// On FabricX the committer QueryService serves authoritative reads, so state
		// inputs are certified by trusting the vault's committed read rather than by
		// chaincode endorsement. Register the trusted-read certifier as the state
		// Certifier; the state package resolves it per network.
		c.Provide(func() state.Certifier { return &state.TrustedReadCertifier{} }),
	)
	return err
}

// Init registers the services that views look up in the registry.
func (m *Module) Init(_ context.Context, c *dig.Container) error {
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
// when the node stops. It runs before the Fabric module's PostStart, which starts the channels:
// a Chaguar channel gets its listener manager when its committer starts.
func (m *Module) Start(ctx context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	return c.Invoke(func(p *finalityimpl.Provider) { p.Initialize(ctx) })
}
