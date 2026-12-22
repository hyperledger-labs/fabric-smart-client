/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	fvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

func newFabricDriver(in struct {
	dig.In
	ConfigProvider  fns.Provider
	MetricsProvider metrics.Provider
	ConnState       *connstate.Metrics
	EndpointService identity.EndpointService
	IDProvider      identity.ViewIdentityProvider
	KVS             *kvs.KVS
	AuditInfoKVS    vstore.AuditInfoStore
	SignerKVS       vstore.SignerInfoStore
	ChannelFactory  channelFactory
	SigCacheSize    sigconfig.CacheSize
},
) fns.NamedDriver {
	d := fns.NamedDriver{
		Name: fabric.DriverName,
		Driver: network.NewDriver(
			in.ConfigProvider,
			in.MetricsProvider,
			in.ConnState,
			in.EndpointService,
			in.ChannelFactory,
			in.IDProvider,
			in.SignerKVS,
			in.AuditInfoKVS,
			in.KVS,
			int(in.SigCacheSize),
		),
	}
	return d
}

// channelFactory is the dig key of the Fabric channel factory newFabricDriver consumes.
type channelFactory network.ChannelFactory

func newFabricChannelFactory(in struct {
	dig.In
	ConfigProvider  fns.Provider
	EnvelopeKVS     storage.EnvelopeStore
	MetadataKVS     storage.MetadataStore
	EndorseTxKVS    storage.EndorseTxStore
	Publisher       vdriver.Publisher
	TracerProvider  tracing.Provider
	Drivers         multiplexed.Driver
	MetricsProvider metrics.Provider
	ConnState       *connstate.Metrics
	Rejections      *security.Rejections `optional:"true"`
},
) network.ChannelFactory {
	flmTracer := committer.NewFinalityListenerTracer(in.TracerProvider)
	channelConfigProvider := network.NewChannelConfigProvider(in.ConfigProvider)
	return network.NewChannelFactory(
		in.ConfigProvider,
		in.EnvelopeKVS,
		in.MetadataKVS,
		in.EndorseTxKVS,
		in.Drivers,
		func(_ string, configService config.Network, vaultStore fstore.VaultStore) (*vault.Vault, error) {
			cachedVault := fvault.NewCachedVault(vaultStore, configService.VaultTXStoreCacheSize())
			return vault.NewVault(cachedVault, in.MetricsProvider, in.TracerProvider), nil
		},
		channelConfigProvider,
		func(
			channelName string,
			nw driver.FabricNetworkService,
			cfg config.Network,
			chaincodeManager driver.ChaincodeManager,
		) (driver.Ledger, error) {
			return ledger.New(
				channelName,
				chaincodeManager,
				nw.LocalMembership(),
				cfg,
				nw.TransactionManager(),
			), nil
		},
		func(
			channel string,
			nw driver.FabricNetworkService,
			envelopeService driver.EnvelopeService,
			transactionService driver.EndorserTransactionService,
			vault rwset.RWSetInspector,
		) (driver.RWSetLoader, error) {
			return rwset.NewLoader(
				nw.Name(),
				channel,
				envelopeService,
				transactionService,
				nw.TransactionManager(),
				vault,
			), nil
		},
		func(
			nw driver.FabricNetworkService,
			cfg config.Network,
			channelName string,
			vault committer.Vault,
			envelopeService driver.EnvelopeService,
			ledger driver.Ledger,
			rwSetLoader driver.RWSetLoader,
			channelMembershipService membership.MembershipService,
			fabricFinality committer.FabricFinality,
			quiet bool,
		) (network.CommitterService, error) {
			os, ok := nw.OrderingService().(committer.OrderingService)
			if !ok {
				return nil, errors.New("ordering service is not a committer.OrderingService")
			}
			txProcessor, ok := nw.ProcessorManager().(committer.TxProcessor)
			if !ok {
				return nil, errors.New("processor manager is not a committer.TxProcessor")
			}
			channelConfig, err := channelConfigProvider.GetChannelConfig(nw.Name(), channelName)
			if err != nil {
				return nil, err
			}
			c := committer.New(
				cfg,
				channelConfig,
				vault,
				envelopeService,
				ledger,
				rwSetLoader,
				txProcessor,
				in.Publisher,
				channelMembershipService,
				os,
				fabricFinality,
				nw.TransactionManager(),
				committer.NewSerialDependencyResolver(),
				quiet,
				committer.NewFinalityListenerManager(flmTracer),
				in.TracerProvider,
				in.MetricsProvider,
			)
			c.Rejections = in.Rejections
			return c, nil
		},
		func(
			nw driver.FabricNetworkService,
			cfg config.Network,
			channel string,
			peerClients delivery.Services,
			ledger driver.Ledger,
			vault delivery.Vault,
			callback driver.BlockCallback,
		) (network.DeliveryService, error) {
			channelConfig, err := channelConfigProvider.GetChannelConfig(nw.Name(), channel)
			if err != nil {
				return nil, err
			}
			return delivery.NewService(
				channel,
				channelConfig,
				nw.Name(),
				nw.LocalMembership(),
				cfg,
				peerClients,
				ledger,
				vault,
				nw.TransactionManager(),
				callback,
				in.TracerProvider,
				in.ConnState,
				[]cb.HeaderType{cb.HeaderType_ENDORSER_TRANSACTION},
				committer.IsFabricValid,
			)
		},
		membership.NewService,
		true)
}

// The store constructors open their store under ctx; provideStores calls them in Init, and
// the store opener calls them again under the context of node migrate.
func newEndorseTxStore(ctx context.Context, config vdriver.ConfigService, drivers multiplexed.Driver) (storage.EndorseTxStore, error) {
	return storage.NewEndorseTxStore(ctx, config, drivers, "default")
}

func newMetadataStore(ctx context.Context, config vdriver.ConfigService, drivers multiplexed.Driver) (storage.MetadataStore, error) {
	return storage.NewMetadataStore(ctx, config, drivers, "default")
}

func newEnvelopeStore(ctx context.Context, config vdriver.ConfigService, drivers multiplexed.Driver) (storage.EnvelopeStore, error) {
	return storage.NewEnvelopeStore(ctx, config, drivers, "default")
}

// newMultiplexedDriver builds the storage driver of the Fabric stores over the drivers of
// fstore.DriversGroup. It fails if two of them share a name.
func newMultiplexedDriver(in struct {
	dig.In
	ConfigService vdriver.ConfigService
	Drivers       []fstore.NamedDriver `group:"fabric-db-drivers" optional:"false"`
},
) (multiplexed.Driver, error) {
	seen := map[vstore.PersistenceType]bool{}
	for _, d := range in.Drivers {
		if seen[d.Name] {
			return multiplexed.Driver{}, errors.Errorf("two storage drivers are named [%s] in the %s group", d.Name, fstore.DriversGroup)
		}
		seen[d.Name] = true
	}
	return multiplexed.NewDriver(in.ConfigService, in.Drivers...), nil
}
