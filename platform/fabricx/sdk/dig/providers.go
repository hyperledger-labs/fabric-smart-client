/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/channel"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/membership"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/transaction/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/fns"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx"
	finalityapi "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/events"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

func newDriver(in struct {
	dig.In
	ConfigProvider  config.Provider
	MetricsProvider metrics.Provider
	ConnState       *connstate.Metrics
	EndpointService identity.EndpointService
	IDProvider      identity.ViewIdentityProvider
	KVS             *kvs.KVS
	SignerInfoStore dbdriver.SignerInfoStore
	AuditInfoStore  dbdriver.AuditInfoStore
	ChannelProvider ChannelProvider
	IdentityLoaders []identity.NamedIdentityLoader `group:"identity-loaders"`
},
) core.NamedDriver {
	d := core.NamedDriver{
		Name: fabricx.DriverName,
		Driver: fns.NewProvider(
			in.ConfigProvider,
			in.MetricsProvider,
			in.ConnState,
			in.EndpointService,
			in.ChannelProvider,
			in.IDProvider,
			in.IdentityLoaders,
			in.KVS,
			in.SignerInfoStore,
			in.AuditInfoStore,
		),
	}
	return d
}

type ChannelProvider generic.ChannelProvider

func newChannelProvider(in struct {
	dig.In
	ConfigProvider          config.Provider
	KVS                     *kvs.KVS
	LedgerProvider          *ledger.Provider
	Publisher               events.Publisher
	TracerProvider          trace.TracerProvider
	MetricsProvider         metrics.Provider
	QueryServiceProvider    queryservice.Provider
	ListenerManagerProvider finalityapi.ListenerManagerProvider
	IdentityLoaders         []identity.NamedIdentityLoader `group:"identity-loaders"`
	EndpointService         identity.EndpointService
	IDProvider              identity.ViewIdentityProvider
	EnvelopeStore           fdriver.EnvelopeStore
	MetadataStore           fdriver.MetadataStore
	EndorseTxStore          fdriver.EndorseTxStore
	Drivers                 multiplexed.Driver
},
) generic.ChannelProvider {
	channelConfigProvider := generic.NewChannelConfigProvider(in.ConfigProvider)
	return channel.NewProvider(
		in.ConfigProvider,
		in.EnvelopeStore,
		in.MetadataStore,
		in.EndorseTxStore,
		in.Drivers,
		func(channelName string, configService fdriver.ConfigService, _ driver.VaultStore) (fdriver.Vault, error) {
			return vault.New(configService, channelName, in.QueryServiceProvider, in.MetadataStore)
		},
		channelConfigProvider,
		func(channelName string, nw fdriver.FabricNetworkService, _ fdriver.ChaincodeManager) (fdriver.Ledger, error) {
			return in.LedgerProvider.NewLedger(nw.Name(), channelName)
		},
		func(channel string, nw fdriver.FabricNetworkService, envelopeService fdriver.EnvelopeService, transactionService fdriver.EndorserTransactionService, vault fdriver.RWSetInspector) (fdriver.RWSetLoader, error) {
			return NewRWSetLoader(channel, nw, envelopeService, transactionService, vault), nil
		},
		// delivery service constructor
		func(
			nw fdriver.FabricNetworkService,
			channel string,
			peerManager delivery.Services,
			ledger fdriver.Ledger,
			vault delivery.Vault,
			callback fdriver.BlockCallback,
		) (generic.DeliveryService, error) {
			channelConfig, err := channelConfigProvider.GetChannelConfig(nw.Name(), channel)
			if err != nil {
				return nil, err
			}
			return delivery.NewService(
				channel,
				channelConfig,
				nw.Name(),
				nw.LocalMembership(),
				nw.ConfigService(),
				peerManager,
				ledger,
				vault,
				nw.TransactionManager(),
				callback,
				in.TracerProvider,
				// Fabric-x runs no long-running delivery, only scans, which do not report.
				nil,
				[]cb.HeaderType{cb.HeaderType_MESSAGE},
			)
		},
		// membership service
		func(channelName string) fdriver.MembershipService {
			return membership.NewService(channelName)
		},
		false,
		in.QueryServiceProvider,
		in.ListenerManagerProvider,
	)
}

func NewRWSetLoader(channel string, nw fdriver.FabricNetworkService, envelopeService fdriver.EnvelopeService, transactionService fdriver.EndorserTransactionService, vault fdriver.RWSetInspector) fdriver.RWSetLoader {
	return rwset.NewLoader(nw.Name(), channel, envelopeService, transactionService, nw.TransactionManager(), vault)
}
