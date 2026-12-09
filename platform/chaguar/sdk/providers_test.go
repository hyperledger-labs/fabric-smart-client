/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/dig"
	"google.golang.org/grpc"

	ledger "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/ledger"
	ledgermock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/ledger/mock"
	config "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	identity "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/identity"
	multiplexed "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	queryservice "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	endorsermock "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	metrics "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	disabled "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	kvs "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type fakeSigningIdentity struct{}

func (*fakeSigningIdentity) Serialize() ([]byte, error)  { return []byte("fake-id"), nil }
func (*fakeSigningIdentity) Sign([]byte) ([]byte, error) { return []byte("fake-sig"), nil }

type fakeListenerManager struct{}

func (*fakeListenerManager) AddFinalityListener(context.Context, dbdriver.TxID, fdriver.FinalityListener) error {
	return nil
}

func (*fakeListenerManager) RemoveFinalityListener(context.Context, dbdriver.TxID, fdriver.FinalityListener) error {
	return nil
}

type fakeListenerManagerProvider struct {
	err error
}

func (f *fakeListenerManagerProvider) NewManager(string, string) (finality.ListenerManager, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &fakeListenerManager{}, nil
}

type eventsPublisher struct{}

func (eventsPublisher) Publish(context.Context, driver.Event) {}

func fabricEnabledConfigWithNetwork(t *testing.T) *viewconfig.Provider {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: fabricx
    configMonitor:
      maxRetries: 0
      pollInterval: 1m
    channels:
      - name: default-channel
        default: true
`))
	require.NoError(t, err)
	return p
}

func TestNewDriver(t *testing.T) {
	t.Parallel()

	d := newDriver(struct {
		dig.In
		ConfigProvider  config.Provider
		MetricsProvider metrics.Provider
		ConnState       *connstate.Metrics
		EndpointService identity.EndpointService
		IDProvider      identity.ViewIdentityProvider
		KVS             *kvs.KVS
		SignerInfoStore dbdriver.SignerInfoStore
		AuditInfoStore  dbdriver.AuditInfoStore
		ChannelProvider channelProvider
		IdentityLoaders []identity.NamedIdentityLoader `group:"identity-loaders"`
	}{
		MetricsProvider: &disabled.Provider{},
	})

	require.Equal(t, chaguar.DriverName, d.Name)
	require.NotNil(t, d.Driver)
}

func TestRWSetLoader(t *testing.T) {
	t.Parallel()

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	tmMock := &endorsermock.TransactionManager{}
	fnsMock.TransactionManagerReturns(tmMock)

	loader := newRWSetLoader("testchannel", fnsMock, nil, nil, nil)
	require.NotNil(t, loader)

	// The fabricx loader ignores handler providers, so repeated registration succeeds.
	provider := func(string, string, fdriver.RWSetInspector) fdriver.RWSetPayloadHandler {
		return nil
	}
	require.NoError(t, loader.AddHandlerProvider(cb.HeaderType_MESSAGE, provider))
	require.NoError(t, loader.AddHandlerProvider(cb.HeaderType_MESSAGE, provider))
}

type channelProviderHarness struct {
	configProvider          config.Provider
	ledgerProvider          *ledger.Provider
	queryServiceProvider    *ledgermock.QueryServiceProvider
	listenerManagerProvider finality.ListenerManagerProvider
	fnsMock                 *endorsermock.FabricNetworkService
}

func newChannelProviderHarness(t *testing.T) *channelProviderHarness {
	t.Helper()

	cfg := fabricEnabledConfigWithNetwork(t)
	configProvider, err := config.NewProvider(cfg)
	require.NoError(t, err)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	mockQSProvider := &ledgermock.QueryServiceProvider{}
	mockQS := &ledgermock.QueryService{}
	mockQSProvider.GetReturns(mockQS, nil)
	mockQS.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
		Envelope: &cb.Envelope{},
		Version:  1,
	}, nil)

	mockGRPCProvider := &ledgermock.GRPCClientProvider{}
	mockGRPCProvider.NotificationServiceClientReturns(&grpc.ClientConn{}, nil)
	ledgerProvider := ledger.NewProvider(mockGRPCProvider, mockQSProvider)

	lmMock := &endorsermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	tmMock := &endorsermock.TransactionManager{}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&endorsermock.Ordering{})
	fnsMock.LocalMembershipReturns(lmMock)
	fnsMock.TransactionManagerReturns(tmMock)

	return &channelProviderHarness{
		configProvider:          configProvider,
		ledgerProvider:          ledgerProvider,
		queryServiceProvider:    mockQSProvider,
		listenerManagerProvider: &fakeListenerManagerProvider{},
		fnsMock:                 fnsMock,
	}
}

func (h *channelProviderHarness) buildChannelProvider() channelProvider {
	return newChannelProvider(struct {
		dig.In
		ConfigProvider          config.Provider
		KVS                     *kvs.KVS
		LedgerProvider          *ledger.Provider
		Publisher               driver.Publisher
		TracerProvider          trace.TracerProvider
		MetricsProvider         metrics.Provider
		QueryServiceProvider    queryservice.Provider
		ListenerManagerProvider finality.ListenerManagerProvider
		IdentityLoaders         []identity.NamedIdentityLoader `group:"identity-loaders"`
		EndpointService         identity.EndpointService
		IDProvider              identity.ViewIdentityProvider
		EnvelopeStore           fdriver.EnvelopeStore
		MetadataStore           fdriver.MetadataStore
		EndorseTxStore          fdriver.EndorseTxStore
		Drivers                 multiplexed.Driver
	}{
		ConfigProvider:          h.configProvider,
		LedgerProvider:          h.ledgerProvider,
		Publisher:               eventsPublisher{},
		TracerProvider:          noop.NewTracerProvider(),
		MetricsProvider:         &disabled.Provider{},
		QueryServiceProvider:    h.queryServiceProvider,
		ListenerManagerProvider: h.listenerManagerProvider,
	})
}

func TestNewChannelProvider(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		customize   func(h *channelProviderHarness)
		expectedErr string
	}{
		{
			name: "success",
		},
		{
			name: "vault creation error",
			customize: func(h *channelProviderHarness) {
				h.queryServiceProvider.GetReturns(nil, errors.New("qs-get-failed"))
			},
			expectedErr: "failed creating vault for channel [default-channel]",
		},
		{
			name: "ledger creation error",
			customize: func(h *channelProviderHarness) {
				mockGRPCProvider := &ledgermock.GRPCClientProvider{}
				mockGRPCProvider.NotificationServiceClientReturns(nil, errors.New("no committer reachable"))
				h.ledgerProvider = ledger.NewProvider(mockGRPCProvider, h.queryServiceProvider)
			},
			expectedErr: "failed creating ledger for channel [default-channel]",
		},
		{
			name: "delivery creation error",
			customize: func(h *channelProviderHarness) {
				h.fnsMock.NameReturns("non-existent-network")
			},
			expectedErr: "failed creating delivery for channel [default-channel]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newChannelProviderHarness(t)
			if tt.customize != nil {
				tt.customize(h)
			}

			channelProvider := h.buildChannelProvider()
			require.NotNil(t, channelProvider)

			ch, err := channelProvider.NewChannel(t.Context(), h.fnsMock, "default-channel", false)
			if tt.expectedErr != "" {
				require.ErrorContains(t, err, tt.expectedErr)
				require.Nil(t, ch)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, ch)
			t.Cleanup(func() {
				require.NoError(t, ch.Close())
			})

			require.Equal(t, "default-channel", ch.Name())
			require.NotNil(t, ch.Vault())
			require.NotNil(t, ch.Ledger())
			require.NotNil(t, ch.Committer())
			require.NotNil(t, ch.Delivery())
			require.NotNil(t, ch.RWSetLoader())
		})
	}

	// The channel resolves its listener manager when its committer starts, so a failing
	// listener manager provider fails Start, not the open.
	t.Run("listener manager creation error", func(t *testing.T) {
		t.Parallel()

		h := newChannelProviderHarness(t)
		h.listenerManagerProvider = &fakeListenerManagerProvider{err: errors.New("listener-manager-failed")}
		ch, err := h.buildChannelProvider().NewChannel(t.Context(), h.fnsMock, "default-channel", false)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, ch.Close()) })

		require.ErrorContains(t, ch.Committer().Start(t.Context()), "failed creating listener manager for channel [default-channel]")
	})
}
