/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the Fabric platform's SDK: [Module] wires the Fabric services. A node
// composes it on top of the view module: viewsdk.Compose(r, &viewsdk.Module{}, &Module{}).
package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/state/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/schema"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

var logger = logging.MustGetLogger()

// A binary that links the Fabric module reports its stores, as `version --json` does, without
// installing any SDK.
func init() { migrate.RegisterSchemas("fabric", schema.Schemas) }

// Module wires the Fabric platform's dig providers and drives the lifecycle of the Fabric
// networks: PostStart opens them and Stop closes them. With `fabric.enabled` off it provides
// nothing and every phase does nothing.
type Module struct {
	enabled bool
	// fnsProvider is the provider Start resolved; running is set once PostStart started it,
	// and Stop stops and clears it.
	fnsProvider, running *fns.FSNProvider
}

var (
	_ vdriver.Initializer = (*Module)(nil)
	_ vdriver.Starter     = (*Module)(nil)
	_ vdriver.PostStarter = (*Module)(nil)
	_ vdriver.Stopper     = (*Module)(nil)
)

// Install provides every constructor of the Fabric platform if `fabric.enabled` is set.
func (m *Module) Install(c *dig.Container, cfg vdriver.ConfigService) error {
	m.enabled = cfg.GetBool("fabric.enabled")
	if !m.enabled {
		return nil
	}
	err := errors.Join(
		// Re-provide the already-registered *viewconfig.Provider singleton under the
		// fns.DynamicConfigService interface, so that fns.NewConfig, fns.NewProvider and
		// newFNSProvider can depend on the narrower interface instead of the concrete type.
		c.Provide(vsdk.Identity[*config.Provider](), dig.As(new(fns.DynamicConfigService))),
		c.Provide(fns.NewConfig),
		c.Provide(fns.NewProvider),
		c.Provide(newFabricDriver, dig.Group("fabric-platform-drivers")),
		c.Provide(newFabricChannelFactory, dig.Name("fabric-channel-factory")),
		c.Provide(newFNSProvider),
		c.Provide(vsdk.Identity[*fns.FSNProvider](), dig.As(new(driver.FabricNetworkServiceProvider))),
		c.Provide(vsdk.Identity[*endpoint.Service](), dig.As(new(identity.EndpointService))),
		c.Provide(vsdk.Identity[*id.Provider](), dig.As(new(identity.ViewIdentityProvider))),
		c.Provide(fabric.NewNetworkServiceProvider),
		c.Provide(vault.NewProvider, dig.As(new(state.VaultProvider))),

		c.Provide(postgres.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(sqlite.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(mem.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(newMultiplexedDriver),
		c.Provide(newMetadataStore),
		c.Provide(newEnvelopeStore),
		c.Provide(newEndorseTxStore),
		c.Provide(func() vsdk.StoreOpenerEntry { return newStoreOpener(c) }),
	)
	return err
}

// Init checks that every Fabric store has an in-tree driver for its persistence type, and
// registers the services that views look up in the registry.
func (m *Module) Init(_ context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	if err := c.Invoke(checkStoreDrivers); err != nil {
		return err
	}
	return errors.Join(
		vsdk.Register[*fabric.NetworkServiceProvider](c), // GetFabricNetworkService is used by many components
		vsdk.Register[state.VaultProvider](c),            // state.GetVault and GetVaultForChannel look it up
	)
}

// Start sets the default processor of the networks known at startup.
func (m *Module) Start(_ context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	if err := c.Invoke(registerDefaultProcessors); err != nil {
		return err
	}
	return c.Invoke(func(fnsProvider *fns.FSNProvider) { m.fnsProvider = fnsProvider })
}

// PostStart starts the Fabric networks, and with them delivery and the committer.
func (m *Module) PostStart(ctx context.Context, _ *dig.Container) error {
	if !m.enabled {
		logger.Infof("Fabric platform not enabled, skipping start")
		return nil
	}
	if m.fnsProvider == nil {
		return errors.New("no fabric network provider found")
	}
	if err := m.fnsProvider.Start(ctx); err != nil {
		return errors.Wrap(err, "failed starting fabric network service provider")
	}
	m.running = m.fnsProvider
	return nil
}

// Stop stops the Fabric networks, and with them delivery and the committer. Modules stop
// top-down, so the KVS and the other services of the view module outlive them. The networks
// close without a context, so ctx does not bound it; Node.Stop's teardown timeout does.
func (m *Module) Stop(context.Context) error {
	if m.running == nil {
		return nil
	}
	p := m.running
	m.running = nil
	return errors.WithMessage(p.Stop(), "failed stopping fabric network service provider")
}

// registerDefaultProcessors sets the default state processor of every configured Fabric
// network, built on that network.
func registerDefaultProcessors(cfg *fns.Config, nsp *fabric.NetworkServiceProvider) error {
	for _, name := range cfg.Names() {
		nw, err := nsp.FabricNetworkService(name)
		if err != nil {
			return errors.Wrapf(err, "failed getting fabric network [%s]", name)
		}
		// The processor looks up channels and transaction metadata on the network it is
		// built on, so each network gets one built on itself.
		if err := nw.ProcessorManager().SetDefaultProcessor(state.NewRWSetProcessor(nw)); err != nil {
			return errors.Wrapf(err, "failed setting state processor for fabric network [%s]", name)
		}
	}
	return nil
}
