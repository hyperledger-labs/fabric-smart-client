/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/core/generic/committer"
	commondig "github.com/hyperledger-labs/fabric-smart-client/platform/common/sdk/dig"
	digutils "github.com/hyperledger-labs/fabric-smart-client/platform/common/utils/dig"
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
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

var logger = logging.MustGetLogger()

// SDK wires the Fabric platform's dig providers on top of a base commondig.SDK (typically the view
// SDK) and drives the lifecycle of the resulting *core.FSNProvider.
type SDK struct {
	commondig.SDK
	fnsProvider *core.FSNProvider
	// started is set once PostStart has started fnsProvider, which Stop then stops.
	started bool
}

// NewSDK builds a Fabric SDK on top of a fresh view SDK for the given services.Registry.
func NewSDK(registry services.Registry) *SDK {
	return NewFrom(viewsdk.NewSDK(registry))
}

// NewFrom builds a Fabric SDK on top of an already-constructed base commondig.SDK.
func NewFrom(sdk commondig.SDK) *SDK {
	migrate.RegisterSchemas("fabric", fabricsql.Schemas)
	return &SDK{SDK: sdk}
}

// FabricEnabled reports whether the `fabric.enabled` configuration key is set.
func (p *SDK) FabricEnabled() bool {
	return p.ConfigService().GetBool("fabric.enabled")
}

// Install registers every dig provider needed by the Fabric platform on top of the base SDK.
// It is a no-op (delegating straight to the base SDK) if `fabric.enabled` is not set.
func (p *SDK) Install() error {
	if !p.FabricEnabled() {
		return p.SDK.Install()
	}
	err := errors.Join(
		// Re-provide the already-registered *viewconfig.Provider singleton under the
		// core.DynamicConfigService interface, so that config.NewCore, config.NewProvider and
		// fns.NewProvider can depend on the narrower interface instead of the concrete type.
		p.Container().Provide(digutils.Identity[*viewconfig.Provider](), dig.As(new(core.DynamicConfigService))),
		p.Container().Provide(config.NewCore),
		p.Container().Provide(config.NewProvider),
		p.Container().Provide(committer.NewFinalityListenerManagerProvider[driver.ValidationCode], dig.As(new(driver.ListenerManagerProvider))),
		p.Container().Provide(generic.NewDriver, dig.Group("fabric-platform-drivers")),
		p.Container().Provide(generic.NewChannelProvider, dig.Name("generic-channel-provider")),
		p.Container().Provide(fns.NewProvider),
		p.Container().Provide(digutils.Identity[*core.FSNProvider](), dig.As(new(driver.FabricNetworkServiceProvider))),
		p.Container().Provide(digutils.Identity[*endpoint.Service](), dig.As(new(identity.EndpointService))),
		p.Container().Provide(digutils.Identity[*id.Provider](), dig.As(new(identity.ViewIdentityProvider))),
		p.Container().Provide(fabric.NewNetworkServiceProvider),
		p.Container().Provide(vault.NewService, dig.As(new(state.VaultService))),
		p.Container().Provide(generic.NewEndorserTransactionHandlerProvider),

		p.Container().Provide(fcommitter.NewSerialDependencyResolver, dig.As(new(fcommitter.DependencyResolver))),
		p.Container().Provide(postgres.NewNamedDriver, dig.Group("fabric-db-drivers")),
		p.Container().Provide(sqlite.NewNamedDriver, dig.Group("fabric-db-drivers")),
		p.Container().Provide(mem.NewNamedDriver, dig.Group("fabric-db-drivers")),
		p.Container().Provide(generic.NewMultiplexedDriver),
		p.Container().Provide(generic.NewMetadataStore),
		p.Container().Provide(generic.NewEnvelopeStore),
		p.Container().Provide(generic.NewEndorseTxStore),
		p.Container().Provide(func() viewsdk.StoreOpenerEntry { return newStoreOpener(p.Container()) }),
	)
	if err != nil {
		return err
	}

	if err := p.SDK.Install(); err != nil {
		return err
	}

	// Backward compatibility with SP
	return errors.Join(
		digutils.Register[*fabric.NetworkServiceProvider](p.Container()), // GetFabricNetworkService is used by many components
		digutils.Register[state.VaultService](p.Container()),             // state.GetVaultService is used by views
	)
}

func (p *SDK) Start(ctx context.Context) error {
	if err := p.SDK.Start(ctx); err != nil {
		return err
	}
	if !p.FabricEnabled() {
		return nil
	}

	if err := p.Container().Invoke(registerProcessorsForDrivers); err != nil {
		return err
	}
	if err := p.Container().Invoke(registerRWSetLoaderHandlerProviders); err != nil {
		return err
	}
	if err := p.Container().Invoke(func(fnsProvider *core.FSNProvider) { p.fnsProvider = fnsProvider }); err != nil {
		return err
	}
	return nil
}

func (p *SDK) PostStart(ctx context.Context) error {
	if err := p.SDK.PostStart(ctx); err != nil {
		return err
	}

	if !p.FabricEnabled() {
		logger.Infof("Fabric platform not enabled, skipping start")
		return p.SDK.PostStart(ctx)
	}
	if p.fnsProvider == nil {
		return errors.New("no fabric network provider found")
	}

	if err := p.fnsProvider.Start(ctx); err != nil {
		return errors.Wrap(err, "failed starting fabric network service provider")
	}
	p.started = true

	return nil
}

// Stop stops the Fabric networks, and with them delivery and the committer, and then the SDK it
// wraps, so that the KVS and the other services of the view SDK outlive them.
func (p *SDK) Stop() error {
	var err error
	if p.started {
		p.started = false
		if err = p.fnsProvider.Stop(); err != nil {
			err = errors.WithMessage(err, "failed stopping fabric network service provider")
		}
	}
	return errors.Join(err, p.SDK.Stop())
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

func registerRWSetLoaderHandlerProviders(in struct {
	dig.In
	FSNProvider      *core.FSNProvider
	CoreConfig       *core.Config
	HandlerProviders []generic.RWSetPayloadHandlerProvider `group:"handler-providers"`
},
) error {
	for _, network := range in.CoreConfig.Names() {
		fsn, err := in.FSNProvider.FabricNetworkService(network)
		if err != nil {
			return errors.Wrapf(err, "could not find network service for %s", network)
		}
		for _, channelName := range fsn.ConfigService().ChannelIDs() {
			ch, err := fsn.Channel(channelName)
			if err != nil {
				return errors.Wrapf(err, "could not find channel %s for network %s", channelName, network)
			}
			loader := ch.RWSetLoader()
			for _, handlerProvider := range in.HandlerProviders {
				if err := loader.AddHandlerProvider(handlerProvider.Type, handlerProvider.New); err != nil {
					return errors.Wrapf(err, "failed to add handler to channel %s", channelName)
				}
			}
		}
	}
	return nil
}
