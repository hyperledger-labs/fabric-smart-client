/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the Chaguar platform's SDK. Its [Module] adds the Chaguar driver to the
// Fabric module's drivers (the "fabric-platform-drivers" dig group) and registers the
// Chaguar services: the finality manager provider, the query service provider, the ledger
// provider and the state certifier. The package does not import the Fabric SDK, yet it
// needs the Fabric module, which reads that group and opens the networks. A node composes
// Module on top of the view and Fabric modules:
// viewsdk.Compose(r, &viewsdk.Module{}, &fabricsdk.Module{}, &Module{}). Like the Fabric
// module, it does nothing unless `fabric.enabled` is set.
package sdk

import (
	"context"
	"strings"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	queryserviceimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice"
	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Module extends the Fabric module with the Chaguar platform driver. With `fabric.enabled` off
// it provides nothing and every phase does nothing.
type Module struct {
	enabled bool
}

var (
	_ driver.Initializer = (*Module)(nil)
	_ driver.Starter     = (*Module)(nil)
)

// Install provides the Chaguar driver and its services if `fabric.enabled` is set. It fails if a
// configured Fabric network names the driver "fabricx", the name of the Chaguar driver up to
// v0.31: such a network sets `driver: chaguar`. A network added at runtime is not checked here;
// with "fabricx" it fails to open because no driver of that name is registered.
func (m *Module) Install(c *dig.Container, cfg driver.ConfigService) error {
	m.enabled = cfg.GetBool("fabric.enabled")
	if !m.enabled {
		return nil
	}
	if err := checkRetiredDriver(cfg); err != nil {
		return err
	}
	err := errors.Join(
		// Register the Chaguar platform driver
		c.Provide(newDriver, dig.Group(fns.DriversGroup)),
		c.Provide(newChannelFactory, dig.As(new(channelFactory))),
		c.Provide(config.NewProvider, dig.As(
			new(config.ServiceConfigProvider),
			new(finalityimpl.ServiceConfigProvider),
			new(queryserviceimpl.ServiceConfigProvider),
		)),
		c.Provide(config.NewClientProvider, dig.As(
			new(ledger.GRPCClientProvider),
			new(queryserviceimpl.GRPCClientProvider),
			new(finalityimpl.GRPCClientProvider),
		)),
		c.Provide(ledger.NewProvider),
		c.Provide(finalityimpl.NewProvider),
		c.Provide(vsdk.Identity[*finalityimpl.Provider](), dig.As(new(finality.ManagerProvider))),
		c.Provide(queryserviceimpl.NewProvider, dig.As(new(queryservice.Provider))),
		// On Chaguar the committer QueryService serves authoritative reads, so state
		// inputs are certified by trusting the vault's committed read rather than by
		// chaincode endorsement. Register the trusted-read certifier as the state
		// Certifier; the state package uses it for the networks Fabric's own driver
		// does not run, and the chaincode certifier for the Fabric networks.
		c.Provide(func() state.Certifier { return &state.TrustedReadCertifier{} }),
	)
	return err
}

// retiredDriver is the name of the Chaguar driver up to v0.31.
const retiredDriver = "fabricx"

// checkRetiredDriver fails, naming one of them, if a configured Fabric network's driver is
// retiredDriver.
func checkRetiredDriver(cfg driver.ConfigService) error {
	networks, _ := cfg.RawSubtree("fabric")
	for name := range networks {
		if strings.EqualFold(name, "enabled") {
			continue
		}
		if cfg.GetString("fabric."+name+".driver") == retiredDriver {
			return errors.Errorf("fabric network [%s]: driver [%s] is no longer supported; set driver: chaguar", name, retiredDriver)
		}
	}
	return nil
}

// Init registers the services that views look up in the registry.
func (m *Module) Init(_ context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	// Views look these services up by type through their view.ServiceProvider.
	return errors.Join(
		vsdk.Register[finality.ManagerProvider](c),
		vsdk.Register[queryservice.Provider](c),
		vsdk.Register[*ledger.Provider](c),
		vsdk.Register[state.Certifier](c),
	)
}

// Start makes ctx the base context of the Chaguar finality notifications; ctx is
// cancelled when the node stops. Start opens no stream: a network's notification
// stream opens when its finality Manager is first requested, normally by a channel's
// committer as it starts in the Fabric module's PostStart.
func (m *Module) Start(ctx context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	return c.Invoke(func(p *finalityimpl.Provider) { p.Initialize(ctx) })
}
