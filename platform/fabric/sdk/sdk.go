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
// networks: Init opens them, PostStart starts them and Stop closes them. With `fabric.enabled` off it provides
// nothing and every phase does nothing.
type Module struct {
	enabled bool
	// fnsProvider is the provider Init opened, set before it opens the first channel; Stop
	// stops and clears it.
	fnsProvider *fns.FSNProvider
}

// The dig groups of the Fabric module. A module provides into a group with dig.Group and the
// group's name; a name must be unique in the group, or the node fails at startup.
const (
	// PlatformDriversGroup holds the Fabric platform drivers, by the name a network's driver
	// key selects.
	PlatformDriversGroup = "fabric-platform-drivers"
	// DBDriversGroup holds the storage drivers of the Fabric stores, by the persistence type
	// that selects them.
	DBDriversGroup = "fabric-db-drivers"
)

var (
	_ vdriver.Initializer = (*Module)(nil)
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
		// Re-provide the already-registered *config.Service singleton under the
		// fns.DynamicConfigService interface, so that fns.NewConfig, fns.NewProvider and
		// newFNSProvider can depend on the narrower interface instead of the concrete type.
		c.Provide(vsdk.Identity[*config.Service](), dig.As(new(fns.DynamicConfigService))),
		c.Provide(fns.NewConfig),
		c.Provide(fns.NewProvider),
		c.Provide(newFabricDriver, dig.Group(PlatformDriversGroup)),
		c.Provide(newFabricChannelFactory, dig.As(new(channelFactory))),
		c.Provide(newFNSProvider),
		c.Provide(vsdk.Identity[*fns.FSNProvider](), dig.As(new(driver.FabricNetworkServiceProvider))),
		c.Provide(vsdk.Identity[*endpoint.Service](), dig.As(new(identity.EndpointService))),
		c.Provide(vsdk.Identity[*id.Service](), dig.As(new(identity.ViewIdentityProvider))),
		c.Provide(fabric.NewNetworkServiceProvider),
		c.Provide(vault.NewProvider, dig.As(new(state.VaultProvider))),

		c.Provide(postgres.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(sqlite.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(memory.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(newMultiplexedDriver),
		c.Provide(newMetadataStore),
		c.Provide(newEnvelopeStore),
		c.Provide(newEndorseTxStore),
		c.Provide(func() vsdk.StoreOpenerEntry { return newStoreOpener(c) }),
	)
	return err
}

// Init checks that every Fabric store has an in-tree driver for its persistence type, registers
// the services that views look up in the registry, and opens the configured Fabric networks
// under ctx: it sets the default processor of each network and opens its channels, which opens
// their stores and replays their configuration. Modules initialize bottom-up and start
// top-down, so a module above this one finds the channels open in its own Init and Start, and
// can configure them before PostStart delivers blocks.
func (m *Module) Init(ctx context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	if err := c.Invoke(checkStoreDrivers); err != nil {
		return err
	}
	if err := errors.Join(
		vsdk.Register[*fabric.NetworkServiceProvider](c), // GetFabricNetworkService is used by many components
		vsdk.Register[state.VaultProvider](c),            // state.GetVault and GetVaultForChannel look it up
	); err != nil {
		return err
	}
	return c.Invoke(func(fnsProvider *fns.FSNProvider, nsp *fabric.NetworkServiceProvider) error {
		// A network added at runtime gets its default processor the same way.
		fnsProvider.SetNetworkSetup(func(name string) error { return setDefaultProcessor(nsp, name) })
		m.fnsProvider = fnsProvider
		return errors.Wrap(fnsProvider.Open(ctx), "failed opening fabric networks")
	})
}

// PostStart starts the committer and delivery of every channel Init opened.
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
	return nil
}

// Stop closes the channels Init opened, and stops the delivery and committer PostStart started,
// also when the node failed to start after Init. Modules stop top-down, so the KVS and the other
// services of the view module outlive them. The networks close without a context, so ctx does
// not bound it; Node.Stop's teardown timeout does.
func (m *Module) Stop(context.Context) error {
	if m.fnsProvider == nil {
		return nil
	}
	p := m.fnsProvider
	m.fnsProvider = nil
	return errors.WithMessage(p.Stop(), "failed stopping fabric network service provider")
}

// setDefaultProcessor sets the default state processor of the Fabric network name, built on
// that network.
func setDefaultProcessor(nsp *fabric.NetworkServiceProvider, name string) error {
	nw, err := nsp.FabricNetworkService(name)
	if err != nil {
		return errors.Wrapf(err, "failed getting fabric network [%s]", name)
	}
	// The processor looks up channels and transaction metadata on the network it is built on,
	// so each network gets one built on itself.
	if err := nw.ProcessorManager().SetDefaultProcessor(state.NewRWSetProcessor(nw)); err != nil {
		return errors.Wrapf(err, "failed setting state processor for fabric network [%s]", name)
	}
	return nil
}
