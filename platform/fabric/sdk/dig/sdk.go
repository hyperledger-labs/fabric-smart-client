/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	fcommitter "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/committer"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/identity"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig/fns"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig/generic"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver/memory"
	fabricsql "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver/sql"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver/sql/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state/vault"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

var logger = logging.MustGetLogger()

// A binary that links the Fabric module reports its stores, as `version --json` does, without
// installing any SDK.
func init() { migrate.RegisterSchemas("fabric", fabricsql.Schemas) }

// SDK is the Fabric platform's SDK: the Fabric Module on top of the SDK it is built from,
// typically the view SDK.
type SDK struct {
	fscsdk.SDK
}

// NewSDK builds a Fabric SDK on top of a fresh view SDK for the given services.Registry.
func NewSDK(registry services.Registry) *SDK {
	return NewFrom(viewsdk.NewSDK(registry))
}

// NewFrom builds a Fabric SDK on top of an already-constructed fscsdk.SDK.
func NewFrom(parent fscsdk.SDK) *SDK {
	return &SDK{SDK: fscsdk.Wrap(parent, &Module{})}
}

// FabricEnabled reports whether the `fabric.enabled` configuration key is set.
func (p *SDK) FabricEnabled() bool {
	return p.ConfigService().GetBool("fabric.enabled")
}

// Module wires the Fabric platform's dig providers and drives the lifecycle of the resulting
// *core.FSNProvider. With `fabric.enabled` off it provides nothing and every phase does
// nothing.
type Module struct {
	enabled bool
	// fnsProvider is the provider Start resolved; running is set once PostStart started it,
	// and Stop stops and clears it.
	fnsProvider, running *core.FSNProvider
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
		// core.DynamicConfigService interface, so that config.NewCore, config.NewProvider and
		// fns.NewProvider can depend on the narrower interface instead of the concrete type.
		c.Provide(viewsdk.Identity[*viewconfig.Provider](), dig.As(new(core.DynamicConfigService))),
		c.Provide(config.NewCore),
		c.Provide(config.NewProvider),
		c.Provide(committer.NewFinalityListenerManagerProvider[driver.ValidationCode], dig.As(new(driver.ListenerManagerProvider))),
		c.Provide(generic.NewDriver, dig.Group("fabric-platform-drivers")),
		c.Provide(generic.NewChannelProvider, dig.Name("generic-channel-provider")),
		c.Provide(fns.NewProvider),
		c.Provide(viewsdk.Identity[*core.FSNProvider](), dig.As(new(driver.FabricNetworkServiceProvider))),
		c.Provide(viewsdk.Identity[*endpoint.Service](), dig.As(new(identity.EndpointService))),
		c.Provide(viewsdk.Identity[*id.Provider](), dig.As(new(identity.ViewIdentityProvider))),
		c.Provide(fabric.NewNetworkServiceProvider),
		c.Provide(vault.NewService, dig.As(new(state.VaultService))),
		c.Provide(generic.NewEndorserTransactionHandlerProvider),

		c.Provide(fcommitter.NewSerialDependencyResolver, dig.As(new(fcommitter.DependencyResolver))),
		c.Provide(postgres.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(sqlite.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(mem.NewNamedDriver, dig.Group("fabric-db-drivers")),
		c.Provide(generic.NewMultiplexedDriver),
		c.Provide(generic.NewMetadataStore),
		c.Provide(generic.NewEnvelopeStore),
		c.Provide(generic.NewEndorseTxStore),
		c.Provide(func() viewsdk.StoreOpenerEntry { return newStoreOpener(c) }),
	)
	return err
}

// Init registers the services that views look up in the registry.
func (m *Module) Init(c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	return errors.Join(
		viewsdk.Register[*fabric.NetworkServiceProvider](c), // GetFabricNetworkService is used by many components
		viewsdk.Register[state.VaultService](c),             // state.GetVaultService is used by views
	)
}

// Start sets the default processor of the networks known at startup.
func (m *Module) Start(_ context.Context, c *dig.Container) error {
	if !m.enabled {
		return nil
	}
	if err := c.Invoke(registerProcessorsForDrivers); err != nil {
		return err
	}
	return c.Invoke(func(fnsProvider *core.FSNProvider) { m.fnsProvider = fnsProvider })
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
// top-down, so the KVS and the other services of the view module outlive them.
func (m *Module) Stop() error {
	if m.running == nil {
		return nil
	}
	p := m.running
	m.running = nil
	return errors.WithMessage(p.Stop(), "failed stopping fabric network service provider")
}

func registerProcessorsForDrivers(in struct {
	dig.In
	CoreConfig             *core.Config
	NetworkServiceProvider *fabric.NetworkServiceProvider
	Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
},
) error {
	if len(in.CoreConfig.Names()) == 0 {
		logger.Infof("no fabric networks configured at startup, skipping processor registration")
		return nil
	}

	for _, d := range in.Drivers {
		logger.Infof("trying to install for driver: %s", d.Name)
		c, err := in.CoreConfig.Config(in.CoreConfig.DefaultName())
		if err != nil {
			return errors.Wrap(err, "failed getting config for default fabric network")
		}
		if c.Driver != d.Name {
			logger.Infof("Skipping registration of default network, because its driver is %s. We are registering %s", c.Driver, d.Name)
			continue
		}
		defaultFns, err := in.NetworkServiceProvider.FabricNetworkService("")
		if err != nil {
			return errors.Wrap(err, "could not find default FNS")
		}
		for _, name := range in.CoreConfig.Names() {
			c, err := in.CoreConfig.Config(name)
			if err != nil || c.Driver != d.Name {
				logger.Infof("Skipping registration because network driver [%s] is not the selected driver [%s]", c.Driver, d)
				continue
			}
			logger.Infof("did not skip: %s", c.Driver)
			fns, err := in.NetworkServiceProvider.FabricNetworkService(name)
			if err != nil {
				return errors.Wrapf(err, "could not find FNS [%s]", name)
			}
			if err := fns.ProcessorManager().SetDefaultProcessor(state.NewRWSetProcessor(defaultFns)); err != nil {
				return errors.Wrapf(err, "failed setting state processor for fabric network [%s]", name)
			}
		}
	}

	return nil
}
