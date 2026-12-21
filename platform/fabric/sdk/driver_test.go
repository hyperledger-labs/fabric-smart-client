/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/dig"

	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// fabricEnabledConfig builds a real *config.Service from a minimal Fabric configuration.
// The config declares no networks, so the constructors under test build their (network-less)
// singletons without touching a ledger.
func fabricEnabledConfig(t *testing.T) *config.Service {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	return cs
}

// fabricEnabledConfigWithNetwork builds a *config.Service that configures a network with a channel.
func fabricEnabledConfigWithNetwork(t *testing.T) *config.Service {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: fabric
    channels:
      - name: default-channel
        default: true
`))
	require.NoError(t, err)
	return cs
}

type fakeVaultReader struct {
	fstore.LockedVaultReader
}

func (*fakeVaultReader) Done() error { return nil }

type fakeVaultStore struct {
	fstore.VaultStore
}

func (*fakeVaultStore) NewGlobalLockVaultReader(context.Context) (fstore.LockedVaultReader, error) {
	return &fakeVaultReader{}, nil
}

func (*fakeVaultStore) GetTxStatus(context.Context, driver.TxID) (*fstore.TxStatus, error) {
	return nil, nil
}

func (*fakeVaultStore) Close() error { return nil }

type fakeDBDriver struct {
	endorseTxStore fstore.EndorseTxStore
	metadataStore  fstore.MetadataStore
	envelopeStore  fstore.EnvelopeStore
	vaultStore     fstore.VaultStore
}

func (f *fakeDBDriver) NewEndorseTx(context.Context, vstore.PersistenceName, ...string) (fstore.EndorseTxStore, error) {
	return f.endorseTxStore, nil
}

func (f *fakeDBDriver) NewMetadata(context.Context, vstore.PersistenceName, ...string) (fstore.MetadataStore, error) {
	return f.metadataStore, nil
}

func (f *fakeDBDriver) NewEnvelope(context.Context, vstore.PersistenceName, ...string) (fstore.EnvelopeStore, error) {
	return f.envelopeStore, nil
}

func (f *fakeDBDriver) NewVault(context.Context, vstore.PersistenceName, ...string) (fstore.VaultStore, error) {
	if f.vaultStore != nil {
		return f.vaultStore, nil
	}
	return &fakeVaultStore{}, nil
}

// fakeMultiplexedDriver builds a multiplexed driver over a fake DB driver by exercising
// the newMultiplexedDriver dig constructor.
func fakeMultiplexedDriver(t *testing.T, cfg *config.Service) multiplexed.Driver {
	t.Helper()
	return multiplexedDriverOver(t, cfg, &fakeDBDriver{})
}

// multiplexedDriverOver builds a multiplexed driver that serves the memory persistence with db.
func multiplexedDriverOver(t *testing.T, cfg *config.Service, db fstore.Driver) multiplexed.Driver {
	t.Helper()
	d, err := multiplexedDriverFrom(cfg, fstore.NamedDriver{Name: "memory", Driver: db})
	require.NoError(t, err)
	return d
}

// multiplexedDriverFrom runs the newMultiplexedDriver dig constructor over drivers.
func multiplexedDriverFrom(cfg *config.Service, drivers ...fstore.NamedDriver) (multiplexed.Driver, error) {
	return newMultiplexedDriver(struct {
		dig.In
		ConfigService vdriver.ConfigService
		Drivers       []fstore.NamedDriver `group:"fabric-db-drivers" optional:"false"`
	}{
		ConfigService: cfg,
		Drivers:       drivers,
	})
}

// fakeOrdering implements both driver.Ordering and committer.OrderingService.
type fakeOrdering struct{}

func (*fakeOrdering) Broadcast(context.Context, any) error                 { return nil }
func (*fakeOrdering) SetConsensusType(string) error                        { return nil }
func (*fakeOrdering) Configure(string, []*grpcconn.ConnectionConfig) error { return nil }

// fakeSigningIdentity implements view.SerializableSigner.
type fakeSigningIdentity struct{}

func (*fakeSigningIdentity) Serialize() ([]byte, error)  { return []byte("fake-id"), nil }
func (*fakeSigningIdentity) Sign([]byte) ([]byte, error) { return []byte("fake-sig"), nil }

// TestStoreProviders exercises newMultiplexedDriver together with the three storage-provider
// constructors over a fake DB driver backend.
func TestStoreProviders(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfig(t)
	d := fakeMultiplexedDriver(t, cfg)

	endorseTxStore, err := newEndorseTxStore(t.Context(), cfg, d)
	require.NoError(t, err)
	require.NotNil(t, endorseTxStore)

	metadataStore, err := newMetadataStore(t.Context(), cfg, d)
	require.NoError(t, err)
	require.NotNil(t, metadataStore)

	envelopeStore, err := newEnvelopeStore(t.Context(), cfg, d)
	require.NoError(t, err)
	require.NotNil(t, envelopeStore)
}

// TestNewFabricDriver exercises the newFabricDriver dig constructor. network.NewDriver (and the sig/identity
// sub-constructors it calls) only store their dependencies at construction, so typed-nil deps are
// enough to drive the body and confirm it returns the Fabric driver under the expected name.
func TestNewFabricDriver(t *testing.T) {
	t.Parallel()

	d := newFabricDriver(struct {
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
	}{
		MetricsProvider: &disabled.Provider{},
		SigCacheSize:    sig.DefaultCacheSize,
	})

	require.Equal(t, fabric.DriverName, d.Name)
	require.NotNil(t, d.Driver)
}

// TestNewFabricChannelFactory exercises the newFabricChannelFactory dig constructor and asserts that the
// returned network.ChannelFactory correctly wires the channel's vault, ledger, committer,
// delivery service, and RWSet loader.
func TestNewFabricChannelFactory(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	d := fakeMultiplexedDriver(t, cfg)

	endorseTxStore, err := newEndorseTxStore(t.Context(), cfg, d)
	require.NoError(t, err)

	metadataStore, err := newMetadataStore(t.Context(), cfg, d)
	require.NoError(t, err)

	envelopeStore, err := newEnvelopeStore(t.Context(), cfg, d)
	require.NoError(t, err)

	configProvider := fns.NewProvider(cfg)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	channelFactory := newFabricChannelFactory(struct {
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
	}{
		ConfigProvider:  configProvider,
		EnvelopeKVS:     envelopeStore,
		MetadataKVS:     metadataStore,
		EndorseTxKVS:    endorseTxStore,
		TracerProvider:  &noop.TracerProvider{},
		Drivers:         d,
		MetricsProvider: &disabled.Provider{},
	})
	require.NotNil(t, channelFactory)

	lmMock := &fdrivermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	pm := &fakeProcessorManager{}
	tmMock := &fdrivermock.TransactionManager{}

	fnsMock := &fdrivermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&fakeOrdering{})
	fnsMock.LocalMembershipReturns(lmMock)
	fnsMock.ProcessorManagerReturns(pm)
	fnsMock.TransactionManagerReturns(tmMock)
	fnsMock.SignerServiceReturns(nil)

	ch, err := channelFactory.NewChannel(t.Context(), fnsMock, confService, "default-channel", false)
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
}

// newTestChannelFactory builds the Fabric channel factory of the testnet network over d, and
// returns it with the network's configuration.
func newTestChannelFactory(t *testing.T, cfg *config.Service, d multiplexed.Driver) (network.ChannelFactory, fconfig.Network) {
	t.Helper()

	endorseTxStore, err := newEndorseTxStore(t.Context(), cfg, d)
	require.NoError(t, err)

	metadataStore, err := newMetadataStore(t.Context(), cfg, d)
	require.NoError(t, err)

	envelopeStore, err := newEnvelopeStore(t.Context(), cfg, d)
	require.NoError(t, err)

	configProvider := fns.NewProvider(cfg)

	confService, err := configProvider.GetConfig("testnet")
	require.NoError(t, err)

	channelFactory := newFabricChannelFactory(struct {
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
	}{
		ConfigProvider:  configProvider,
		EnvelopeKVS:     envelopeStore,
		MetadataKVS:     metadataStore,
		EndorseTxKVS:    endorseTxStore,
		TracerProvider:  &noop.TracerProvider{},
		Drivers:         d,
		MetricsProvider: &disabled.Provider{},
	})
	require.NotNil(t, channelFactory)
	return channelFactory, confService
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

// TestNewFabricChannelFactory_InvalidOrdering verifies that NewChannel returns an error when
// the network's OrderingService does not implement committer.OrderingService, and closes the
// vault store it opened.
func TestNewFabricChannelFactory_InvalidOrdering(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	vaultStore := &closeRecordingVaultStore{}
	channelFactory, confService := newTestChannelFactory(t, cfg, multiplexedDriverOver(t, cfg, &fakeDBDriver{vaultStore: vaultStore}))

	lmMock := &fdrivermock.LocalMembership{}
	lmMock.DefaultSigningIdentityReturns(&fakeSigningIdentity{})

	fnsMock := &fdrivermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)
	fnsMock.OrderingServiceReturns(&fdrivermock.Ordering{})
	fnsMock.LocalMembershipReturns(lmMock)

	ch, err := channelFactory.NewChannel(t.Context(), fnsMock, confService, "default-channel", false)
	require.ErrorContains(t, err, "ordering service is not a committer.OrderingService")
	require.Nil(t, ch)
	require.True(t, vaultStore.closed, "the failed open closes the vault store")
}

// TestNewFabricChannelFactory_CancelledContext verifies that NewChannel opens the vault store
// under its context: over the memory driver, a cancelled context fails the schema creation.
func TestNewFabricChannelFactory_CancelledContext(t *testing.T) {
	t.Parallel()

	cfg := fabricEnabledConfigWithNetwork(t)
	channelFactory, confService := newTestChannelFactory(t, cfg, multiplexedDriverOver(t, cfg, memory.NewDriver()))

	fnsMock := &fdrivermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ConfigServiceReturns(confService)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ch, err := channelFactory.NewChannel(ctx, fnsMock, confService, "default-channel", false)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "failed creating vault store for channel [default-channel]")
	require.Nil(t, ch)
}

// Two Fabric storage drivers of one name fail the node at startup with an error that names
// it; distinct names do not.
func TestNewMultiplexedDriverRejectsDuplicateNames(t *testing.T) {
	t.Parallel()
	cfg := fabricEnabledConfig(t)
	db := &fakeDBDriver{}
	_, err := multiplexedDriverFrom(cfg, fstore.NamedDriver{Name: "memory", Driver: db}, fstore.NamedDriver{Name: "sqlite", Driver: db})
	require.NoError(t, err)
	_, err = multiplexedDriverFrom(cfg, fstore.NamedDriver{Name: "memory", Driver: db}, fstore.NamedDriver{Name: "memory", Driver: db})
	require.EqualError(t, err, "two storage drivers are named [memory] in the fabric-db-drivers group")
}
