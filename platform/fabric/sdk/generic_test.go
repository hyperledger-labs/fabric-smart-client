/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"testing"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset"
	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	mem "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	endorsermock "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// fabricEnabledConfig builds a real *viewconfig.Provider from a minimal Fabric configuration.
// The config declares no networks, so the constructors under test build their (network-less)
// singletons without touching a ledger.
func fabricEnabledConfig(t *testing.T) *viewconfig.Provider {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	return p
}

// fabricEnabledConfigWithNetwork builds a *viewconfig.Provider that configures a network with a channel.
func fabricEnabledConfigWithNetwork(t *testing.T) *viewconfig.Provider {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: generic
    channels:
      - name: default-channel
        default: true
`))
	require.NoError(t, err)
	return p
}

type fakeVaultReader struct {
	driver.LockedVaultReader
}

func (*fakeVaultReader) Done() error { return nil }

type fakeVaultStore struct {
	driver.VaultStore
}

func (*fakeVaultStore) NewGlobalLockVaultReader(context.Context) (driver.LockedVaultReader, error) {
	return &fakeVaultReader{}, nil
}

func (*fakeVaultStore) GetTxStatus(context.Context, driver.TxID) (*driver.TxStatus, error) {
	return nil, nil
}

func (*fakeVaultStore) Close() error { return nil }

type fakeDBDriver struct {
	endorseTxStore fdbdriver.EndorseTxStore
	metadataStore  fdbdriver.MetadataStore
	envelopeStore  fdbdriver.EnvelopeStore
	vaultStore     driver.VaultStore
}

func (f *fakeDBDriver) NewEndorseTx(context.Context, dbdriver.PersistenceName, ...string) (fdbdriver.EndorseTxStore, error) {
	return f.endorseTxStore, nil
}

func (f *fakeDBDriver) NewMetadata(context.Context, dbdriver.PersistenceName, ...string) (fdbdriver.MetadataStore, error) {
	return f.metadataStore, nil
}

func (f *fakeDBDriver) NewEnvelope(context.Context, dbdriver.PersistenceName, ...string) (fdbdriver.EnvelopeStore, error) {
	return f.envelopeStore, nil
}

func (f *fakeDBDriver) NewVault(context.Context, dbdriver.PersistenceName, ...string) (driver.VaultStore, error) {
	if f.vaultStore != nil {
		return f.vaultStore, nil
	}
	return &fakeVaultStore{}, nil
}

// fakeMultiplexedDriver builds a multiplexed driver over a fake DB driver by exercising
// the newMultiplexedDriver dig constructor.
func fakeMultiplexedDriver(t *testing.T, cfg *viewconfig.Provider) multiplexed.Driver {
	t.Helper()
	return multiplexedDriverOver(t, cfg, &fakeDBDriver{})
}

// multiplexedDriverOver builds a multiplexed driver that serves the memory persistence with db.
func multiplexedDriverOver(t *testing.T, cfg *viewconfig.Provider, db fdbdriver.Driver) multiplexed.Driver {
	t.Helper()
	return newMultiplexedDriver(struct {
		dig.In
		Config  vdriver.ConfigService
		Drivers []fdbdriver.NamedDriver `group:"fabric-db-drivers" optional:"false"`
	}{
		Config: cfg,
		Drivers: []fdbdriver.NamedDriver{
			{
				Name:   "memory",
				Driver: db,
			},
		},
	})
}

// fakeOrdering implements both driver.Ordering and committer.OrderingService.
type fakeOrdering struct{}

func (*fakeOrdering) Broadcast(context.Context, any) error                 { return nil }
func (*fakeOrdering) SetConsensusType(string) error                        { return nil }
func (*fakeOrdering) Configure(string, []*grpcconn.ConnectionConfig) error { return nil }

// fakeSigningIdentity implements driver.SigningIdentity.
type fakeSigningIdentity struct{}

func (*fakeSigningIdentity) Serialize() ([]byte, error)  { return []byte("fake-id"), nil }
func (*fakeSigningIdentity) Sign([]byte) ([]byte, error) { return []byte("fake-sig"), nil }

// TestNewEndorserTransactionHandlerProvider covers the trivial-but-uncovered handler-provider
// constructor: dig.DryRun never runs constructor bodies, so a direct call is the only way to reach
// it. It must advertise the endorser-transaction header type with a non-nil handler factory.
func TestNewEndorserTransactionHandlerProvider(t *testing.T) {
	t.Parallel()

	res := newEndorserTransactionHandlerProvider().Provider
	require.Equal(t, common.HeaderType_ENDORSER_TRANSACTION, res.Type)
	require.NotNil(t, res.New)
}

// TestStoreProviders exercises newMultiplexedDriver together with the three storage-provider
// constructors over a fake DB driver backend.
func TestStoreProviders(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfig(t)
	d := fakeMultiplexedDriver(t, cfg)

	endorseTxStore, err := newEndorseTxStore(cfg, d)
	require.NoError(t, err)
	require.NotNil(t, endorseTxStore)

	metadataStore, err := newMetadataStore(cfg, d)
	require.NoError(t, err)
	require.NotNil(t, metadataStore)

	envelopeStore, err := newEnvelopeStore(cfg, d)
	require.NoError(t, err)
	require.NotNil(t, envelopeStore)
}

// TestNewGenericDriver exercises the newGenericDriver dig constructor. gdriver.NewProvider (and the sig/identity
// sub-constructors it calls) only store their dependencies at construction, so typed-nil deps are
// enough to drive the body and confirm it returns the generic driver under the expected name.
func TestNewGenericDriver(t *testing.T) {
	t.Parallel()

	d := newGenericDriver(struct {
		dig.In
		ConfigProvider  config.Provider
		MetricsProvider metrics.Provider
		ConnState       *connstate.Metrics
		EndpointService identity.EndpointService
		IDProvider      identity.ViewIdentityProvider
		KVS             *kvs.KVS
		AuditInfoKVS    dbdriver.AuditInfoStore
		SignerKVS       dbdriver.SignerInfoStore
		TracerProvider  tracing.Provider
		ChannelProvider generic.ChannelProvider        `name:"generic-channel-provider"`
		IdentityLoaders []identity.NamedIdentityLoader `group:"identity-loaders"`
	}{
		MetricsProvider: &disabled.Provider{},
	})

	require.Equal(t, driver.GenericDriver, d.Name)
	require.NotNil(t, d.Driver)
}

// TestNewGenericChannelProvider exercises the newGenericChannelProvider dig constructor and asserts that the
// returned generic.ChannelProvider correctly wires the channel's vault, ledger, committer,
// delivery service, and RWSet loader.
func TestNewGenericChannelProvider(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	d := fakeMultiplexedDriver(t, cfg)

	endorseTxStore, err := newEndorseTxStore(cfg, d)
	require.NoError(t, err)

	metadataStore, err := newMetadataStore(cfg, d)
	require.NoError(t, err)

	envelopeStore, err := newEnvelopeStore(cfg, d)
	require.NoError(t, err)

	configProvider, err := config.NewProvider(cfg)
	require.NoError(t, err)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	channelProvider := newGenericChannelProvider(struct {
		dig.In
		ConfigProvider   config.Provider
		EnvelopeKVS      driver.EnvelopeStore
		MetadataKVS      driver.MetadataStore
		EndorseTxKVS     driver.EndorseTxStore
		Publisher        vdriver.Publisher
		TracerProvider   tracing.Provider
		Drivers          multiplexed.Driver
		MetricsProvider  metrics.Provider
		ConnState        *connstate.Metrics
		Rejections       *security.Rejections          `optional:"true"`
		HandlerProviders []rwsetPayloadHandlerProvider `group:"handler-providers"`
	}{
		ConfigProvider:   configProvider,
		EnvelopeKVS:      envelopeStore,
		MetadataKVS:      metadataStore,
		EndorseTxKVS:     endorseTxStore,
		TracerProvider:   &noop.TracerProvider{},
		Drivers:          d,
		MetricsProvider:  &disabled.Provider{},
		HandlerProviders: []rwsetPayloadHandlerProvider{newEndorserTransactionHandlerProvider().Provider},
	})
	require.NotNil(t, channelProvider)

	lmMock := &endorsermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	pm := &fakeProcessorManager{}
	tmMock := &endorsermock.TransactionManager{}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&fakeOrdering{})
	fnsMock.LocalMembershipReturns(lmMock)
	fnsMock.ProcessorManagerReturns(pm)
	fnsMock.TransactionManagerReturns(tmMock)
	fnsMock.SignerServiceReturns(nil)

	ch, err := channelProvider.NewChannel(t.Context(), fnsMock, "default-channel", false)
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
	// The channel's loader already has the handler of the group.
	require.ErrorContains(t,
		ch.RWSetLoader().AddHandlerProvider(common.HeaderType_ENDORSER_TRANSACTION, rwset.NewEndorserTransactionHandler),
		"already defined")
}

// newTestChannelProvider builds the generic channel provider of the testnet network over d,
// and returns it with the network's configuration.
func newTestChannelProvider(t *testing.T, cfg *viewconfig.Provider, d multiplexed.Driver) (generic.ChannelProvider, driver.ConfigService) {
	t.Helper()

	endorseTxStore, err := newEndorseTxStore(cfg, d)
	require.NoError(t, err)

	metadataStore, err := newMetadataStore(cfg, d)
	require.NoError(t, err)

	envelopeStore, err := newEnvelopeStore(cfg, d)
	require.NoError(t, err)

	configProvider, err := config.NewProvider(cfg)
	require.NoError(t, err)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	channelProvider := newGenericChannelProvider(struct {
		dig.In
		ConfigProvider   config.Provider
		EnvelopeKVS      driver.EnvelopeStore
		MetadataKVS      driver.MetadataStore
		EndorseTxKVS     driver.EndorseTxStore
		Publisher        vdriver.Publisher
		TracerProvider   tracing.Provider
		Drivers          multiplexed.Driver
		MetricsProvider  metrics.Provider
		ConnState        *connstate.Metrics
		Rejections       *security.Rejections          `optional:"true"`
		HandlerProviders []rwsetPayloadHandlerProvider `group:"handler-providers"`
	}{
		ConfigProvider:  configProvider,
		EnvelopeKVS:     envelopeStore,
		MetadataKVS:     metadataStore,
		EndorseTxKVS:    endorseTxStore,
		TracerProvider:  &noop.TracerProvider{},
		Drivers:         d,
		MetricsProvider: &disabled.Provider{},
	})
	require.NotNil(t, channelProvider)
	return channelProvider, confService
}

// closeRecordingVaultStore is a vault store that records whether it was closed.
type closeRecordingVaultStore struct {
	fakeVaultStore
	closed bool
}

func (s *closeRecordingVaultStore) Close() error {
	s.closed = true
	return nil
}

// TestNewGenericChannelProvider_InvalidOrdering verifies that NewChannel returns an error when
// the network's OrderingService does not implement committer.OrderingService, and closes the
// vault store it opened.
func TestNewGenericChannelProvider_InvalidOrdering(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	vaultStore := &closeRecordingVaultStore{}
	channelProvider, confService := newTestChannelProvider(t, cfg, multiplexedDriverOver(t, cfg, &fakeDBDriver{vaultStore: vaultStore}))

	lmMock := &endorsermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&endorsermock.Ordering{})
	fnsMock.LocalMembershipReturns(lmMock)

	ch, err := channelProvider.NewChannel(t.Context(), fnsMock, "default-channel", false)
	require.ErrorContains(t, err, "ordering service is not a committer.OrderingService")
	require.Nil(t, ch)
	require.True(t, vaultStore.closed, "the failed open closes the vault store")
}

// TestNewGenericChannelProvider_CancelledContext verifies that NewChannel opens the vault store
// under its context: over the memory driver, a cancelled context fails the schema creation.
func TestNewGenericChannelProvider_CancelledContext(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	channelProvider, confService := newTestChannelProvider(t, cfg, multiplexedDriverOver(t, cfg, mem.NewDriver()))

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ch, err := channelProvider.NewChannel(ctx, fnsMock, "default-channel", false)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "failed creating vault store for channel [default-channel]")
	require.Nil(t, ch)
}
