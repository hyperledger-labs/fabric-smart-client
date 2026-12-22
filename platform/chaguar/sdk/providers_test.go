/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"testing"

	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/dig"
	"google.golang.org/grpc"

	cmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/mock"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type fakeSigningIdentity struct{}

func (*fakeSigningIdentity) Serialize() ([]byte, error)  { return []byte("fake-id"), nil }
func (*fakeSigningIdentity) Sign([]byte) ([]byte, error) { return []byte("fake-sig"), nil }

type fakeListenerManager struct{}

func (*fakeListenerManager) AddFinalityListener(context.Context, fdriver.TxID, fdriver.FinalityListener) error {
	return nil
}

func (*fakeListenerManager) RemoveFinalityListener(context.Context, fdriver.TxID, fdriver.FinalityListener) error {
	return nil
}

type fakeListenerManagerProvider struct {
	err error
}

func (f *fakeListenerManagerProvider) Manager(string) (finality.Manager, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &fakeListenerManager{}, nil
}

type eventsPublisher struct{}

func (eventsPublisher) Publish(context.Context, vdriver.Event) {}

func fabricEnabledConfigWithNetwork(t *testing.T) *config.Service {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: chaguar
    configMonitor:
      maxRetries: 0
      pollInterval: 1m
    channels:
      - name: default-channel
        default: true
`))
	require.NoError(t, err)
	return cs
}

func TestNewDriver(t *testing.T) {
	t.Parallel()

	d := newDriver(struct {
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
	}{
		MetricsProvider: &disabled.Provider{},
		SigCacheSize:    sig.DefaultCacheSize,
	})

	require.Equal(t, chaguar.DriverName, d.Name)
	require.NotNil(t, d.Driver)
}

func TestRWSetLoader(t *testing.T) {
	t.Parallel()

	fnsMock := &fdrivermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	tmMock := &fdrivermock.TransactionManager{}
	fnsMock.TransactionManagerReturns(tmMock)

	loader := newRWSetLoader("testchannel", fnsMock, nil, nil, nil)
	require.NotNil(t, loader)
}

type channelFactoryHarness struct {
	configProvider          fns.Provider
	ledgerProvider          *ledger.Provider
	queryServiceProvider    *cmock.Provider
	finalityManagerProvider finality.ManagerProvider
	fnsMock                 *fdrivermock.FabricNetworkService
	config                  fconfig.Network
}

func newChannelFactoryHarness(t *testing.T) *channelFactoryHarness {
	t.Helper()

	cfg := fabricEnabledConfigWithNetwork(t)
	configProvider := fns.NewProvider(cfg)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	mockQSProvider := &cmock.Provider{}
	mockQS := &cmock.QueryService{}
	mockQSProvider.GetReturns(mockQS, nil)
	mockQS.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
		Envelope: &cb.Envelope{},
		Version:  1,
	}, nil)

	mockGRPCProvider := &cmock.GRPCClientProvider{}
	mockGRPCProvider.NotificationServiceClientReturns(&grpc.ClientConn{}, nil)
	ledgerProvider := ledger.NewProvider(mockGRPCProvider, mockQSProvider)

	lmMock := &fdrivermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	tmMock := &fdrivermock.TransactionManager{}

	fnsMock := &fdrivermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&fdrivermock.Ordering{})
	fnsMock.LocalMembershipReturns(lmMock)
	fnsMock.TransactionManagerReturns(tmMock)

	return &channelFactoryHarness{
		configProvider:          configProvider,
		ledgerProvider:          ledgerProvider,
		queryServiceProvider:    mockQSProvider,
		finalityManagerProvider: &fakeListenerManagerProvider{},
		fnsMock:                 fnsMock,
		config:                  confService,
	}
}

func (h *channelFactoryHarness) buildChannelFactory() channelFactory {
	return newChannelFactory(struct {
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
	}{
		ConfigProvider:          h.configProvider,
		LedgerProvider:          h.ledgerProvider,
		Publisher:               eventsPublisher{},
		TracerProvider:          noop.NewTracerProvider(),
		MetricsProvider:         &disabled.Provider{},
		QueryServiceProvider:    h.queryServiceProvider,
		FinalityManagerProvider: h.finalityManagerProvider,
	})
}

func TestNewChannelFactory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		channel     string // default-channel if empty
		customize   func(h *channelFactoryHarness)
		expectedErr string
	}{
		{
			name: "success",
		},
		{
			name: "vault creation error",
			customize: func(h *channelFactoryHarness) {
				h.queryServiceProvider.GetReturns(nil, errors.New("qs-get-failed"))
			},
			expectedErr: "failed creating vault for channel [default-channel]",
		},
		{
			name: "ledger creation error",
			customize: func(h *channelFactoryHarness) {
				mockGRPCProvider := &cmock.GRPCClientProvider{}
				mockGRPCProvider.NotificationServiceClientReturns(nil, errors.New("no committer reachable"))
				h.ledgerProvider = ledger.NewProvider(mockGRPCProvider, h.queryServiceProvider)
			},
			expectedErr: "failed creating ledger for channel [default-channel]",
		},
		{
			name: "unknown network",
			customize: func(h *channelFactoryHarness) {
				h.fnsMock.NameReturns("non-existent-network")
			},
			expectedErr: "failed getting channel config for [default-channel]",
		},
		{
			name:        "unconfigured channel",
			channel:     "typo",
			expectedErr: "channel [typo] is not configured under fabric.testnet.channels",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newChannelFactoryHarness(t)
			if tt.customize != nil {
				tt.customize(h)
			}

			channelFactory := h.buildChannelFactory()
			require.NotNil(t, channelFactory)

			channel := tt.channel
			if channel == "" {
				channel = "default-channel"
			}
			ch, err := channelFactory.NewChannel(t.Context(), h.fnsMock, h.config, channel, false)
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

		h := newChannelFactoryHarness(t)
		h.finalityManagerProvider = &fakeListenerManagerProvider{err: errors.New("listener-manager-failed")}
		ch, err := h.buildChannelFactory().NewChannel(t.Context(), h.fnsMock, h.config, "default-channel", false)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, ch.Close()) })

		require.ErrorContains(t, ch.Committer().Start(t.Context()), "failed creating listener manager of network [testnet] for channel [default-channel]")
	})
}

func TestIsChaguarCommitted(t *testing.T) {
	t.Parallel()
	for status, want := range map[committerpb.Status]bool{
		committerpb.Status_COMMITTED:                true,
		committerpb.Status_STATUS_UNSPECIFIED:       false,
		committerpb.Status_ABORTED_MVCC_CONFLICT:    false,
		committerpb.Status_REJECTED_DUPLICATE_TX_ID: false,
	} {
		require.Equal(t, want, isChaguarCommitted(uint8(status)), status.String())
	}
}
