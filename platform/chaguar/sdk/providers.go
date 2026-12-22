/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/membership"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/network"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/transaction/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/vault"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	fmembership "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	fnetwork "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	frwset "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

func newDriver(in struct {
	dig.In
	ConfigProvider  fns.Provider
	MetricsProvider metrics.Provider
	ConnState       *connstate.Metrics
	EndpointService identity.EndpointService
	IDProvider      identity.ViewIdentityProvider
	KVS             *kvs.KVS
	SignerInfoStore vstore.SignerInfoStore
	AuditInfoStore  vstore.AuditInfoStore
	ChannelFactory  channelFactory
	SigCacheSize    sigconfig.CacheSize
},
) fns.NamedDriver {
	d := fns.NamedDriver{
		Name: chaguar.DriverName,
		Driver: network.NewDriver(
			in.ConfigProvider,
			in.MetricsProvider,
			in.ConnState,
			in.EndpointService,
			in.ChannelFactory,
			in.IDProvider,
			in.KVS,
			in.SignerInfoStore,
			in.AuditInfoStore,
			int(in.SigCacheSize),
		),
	}
	return d
}

// channelFactory is the dig key of the Chaguar channel factory newDriver consumes.
type channelFactory fnetwork.ChannelFactory

func newChannelFactory(in struct {
	dig.In
	ConfigProvider          fns.Provider
	KVS                     *kvs.KVS
	LedgerProvider          *ledger.Provider
	Publisher               vdriver.Publisher
	TracerProvider          trace.TracerProvider
	MetricsProvider         metrics.Provider
	QueryServiceProvider    queryservice.Provider
	FinalityManagerProvider finality.ManagerProvider
	EndpointService         identity.EndpointService
	IDProvider              identity.ViewIdentityProvider
	EnvelopeStore           storage.EnvelopeStore
	MetadataStore           storage.MetadataStore
	EndorseTxStore          storage.EndorseTxStore
},
) fnetwork.ChannelFactory {
	channelConfigProvider := fnetwork.NewChannelConfigProvider(in.ConfigProvider)
	return channel.NewFactory(
		in.EnvelopeStore,
		in.MetadataStore,
		in.EndorseTxStore,
		func(channelName string, configService fconfig.Network, _ fstore.VaultStore) (fdriver.Vault, error) {
			return vault.New(configService, channelName, in.QueryServiceProvider, in.MetadataStore)
		},
		channelConfigProvider,
		func(_ string, nw fdriver.FabricNetworkService, _ fdriver.ChaincodeManager) (fdriver.Ledger, error) {
			return in.LedgerProvider.Ledger(nw.Name())
		},
		func(channel string, nw fdriver.FabricNetworkService, envelopeService fdriver.EnvelopeService, transactionService fdriver.EndorserTransactionService, vault frwset.RWSetInspector) (fdriver.RWSetLoader, error) {
			return newRWSetLoader(channel, nw, envelopeService, transactionService, vault), nil
		},
		// delivery service constructor
		func(
			nw fdriver.FabricNetworkService,
			cfg fconfig.Network,
			channel string,
			peerClients delivery.Services,
			ledger fdriver.Ledger,
			vault delivery.Vault,
			callback fdriver.BlockCallback,
		) (fnetwork.DeliveryService, error) {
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
				// Chaguar runs no long-running delivery, only scans, which do not report.
				nil,
				[]cb.HeaderType{cb.HeaderType_MESSAGE},
				isChaguarCommitted,
			)
		},
		// membership service
		func(channelName string) fmembership.MembershipService {
			return membership.NewService(channelName)
		},
		in.QueryServiceProvider,
		in.FinalityManagerProvider,
	)
}

// isChaguarCommitted reports whether code, an entry of a Chaguar block's
// validation flags, is the committer status COMMITTED.
func isChaguarCommitted(code uint8) bool {
	return committerpb.Status(code) == committerpb.Status_COMMITTED
}

func newRWSetLoader(channelName string, nw fdriver.FabricNetworkService, envelopeService fdriver.EnvelopeService, transactionService fdriver.EndorserTransactionService, rwSetInspector frwset.RWSetInspector) fdriver.RWSetLoader {
	return rwset.NewLoader(nw.Name(), channelName, envelopeService, transactionService, nw.TransactionManager(), rwSetInspector)
}
