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

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/identity"
	mem "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/memory"
	fabricsql "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/state/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

var logger = logging.MustGetLogger()

// A binary that links the Fabric module reports its stores, as `version --json` does, without
// installing any SDK.
func init() { migrate.RegisterSchemas("fabric", fabricsql.Schemas) }

// Module wires the Fabric platform's dig providers and drives the lifecycle of the resulting
// *core.FSNProvider. With `fabric.enabled` off it provides nothing and every phase does
// nothing.
type Module struct {
	enabled bool
	// fnsProvider is the provider Init opened; running is set once PostStart started it,
	// and Stop stops and clears it.
	fnsProvider, running *core.FSNProvider
}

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
		// Re-provide the already-registered *viewconfig.Provider singleton under the
		// core.DynamicConfigService interface, so that config.NewCore, config.NewProvider and
		// newFNSProvider can depend on the narrower interface instead of the concrete type.
		c.Provide(viewsdk.Identity[*viewconfig.Provider](), dig.As(new(core.DynamicConfigService))),
		c.Provide(config.NewCore),
		c.Provide(config.NewProvider),
		c.Provide(committer.NewFinalityListenerManagerProvider, dig.As(new(driver.ListenerManagerProvider))),
		c.Provide(newGenericDriver, dig.Group("fabric-platform-drivers")),
		c.Provide(newGenericChannelProvider, dig.Name("generic-channel-provider")),
		c.Provide(newFNSProvider),
		c.Provide(viewsdk.Identity[*core.FSNProvider](), dig.As(new(driver.FabricNetworkServiceProvider))),
		c.Provide(viewsdk.Identity[*endpoint.Service](), dig.As(new(identity.EndpointService))),
		c.Provide(viewsdk.Identity[*id.Provider](), dig.As(new(identity.ViewIdentityProvider))),
		c.Provide(fabric.NewNetworkServiceProvider),
		c.Provide(vault.NewService, dig.As(new(state.VaultService))),
		c.Provide(newEndorserTransactionHandlerProvider),

		c.Provide(postgres.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(sqlite.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(mem.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(newMultiplexedDriver),
		c.Provide(newMetadataStore),
		c.Provide(newEnvelopeStore),
		c.Provide(newEndorseTxStore),
		c.Provide(func() viewsdk.StoreOpenerEntry { return newStoreOpener(c) }),
	)
	return err
}

// Init registers the services that views look up in the registry, and opens the configured
// Fabric networks under ctx: it sets the default processor of each network and opens its
// channels, which opens their stores and replays their configuration. Modules initialize
// bottom-up and start top-down, so a module above this one finds the channels open in its own
// Init and Start, and can configure them before PostStart delivers blocks.
func (m *Module) Init(ctx context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	if err := errors.Join(
		viewsdk.Register[*fabric.NetworkServiceProvider](c), // GetFabricNetworkService is used by many components
		viewsdk.Register[state.VaultService](c),             // state.GetVaultService is used by views
	); err != nil {
		return err
	}
	return c.Invoke(func(fnsProvider *core.FSNProvider, nsp *fabric.NetworkServiceProvider) error {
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

// setDefaultProcessor sets the default state processor of the Fabric network name, built on
// that network.
func setDefaultProcessor(nsp *fabric.NetworkServiceProvider, name string) error {
	fns, err := nsp.FabricNetworkService(name)
	if err != nil {
		return errors.Wrapf(err, "failed getting fabric network [%s]", name)
	}
	// The processor looks up channels and transaction metadata on the network it is built on,
	// so each network gets one built on itself.
	if err := fns.ProcessorManager().SetDefaultProcessor(state.NewRWSetProcessor(fns)); err != nil {
		return errors.Wrapf(err, "failed setting state processor for fabric network [%s]", name)
	}
	return nil
}
