/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	fmembership "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	frwset "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type (
	stubEnvelopeStore  struct{ storage.EnvelopeStore }
	stubMetadataStore  struct{ storage.MetadataStore }
	stubEndorseTxStore struct{ storage.EndorseTxStore }
)

func TestNewFactory(t *testing.T) {
	t.Parallel()

	eKVS := &stubEnvelopeStore{}
	mKVS := &stubMetadataStore{}
	etKVS := &stubEndorseTxStore{}
	ccProv := &stubChannelConfigProvider{}
	qsProv := &mockQueryServiceProvider{}
	lmProv := &mockListenerManagerProvider{}

	vaultCtor := func(string, config.Network, fstore.VaultStore) (fdriver.Vault, error) { return nil, nil }
	ledgerCtor := LedgerConstructor(func(string, fdriver.FabricNetworkService, fdriver.ChaincodeManager) (fdriver.Ledger, error) {
		return nil, nil
	})
	rwsetCtor := RWSetLoaderConstructor(func(string, fdriver.FabricNetworkService, fdriver.EnvelopeService, fdriver.EndorserTransactionService, frwset.RWSetInspector) (fdriver.RWSetLoader, error) {
		return nil, nil
	})
	deliveryCtor := DeliveryConstructor(func(fdriver.FabricNetworkService, config.Network, string, delivery.Services, fdriver.Ledger, delivery.Vault, fdriver.BlockCallback) (network.DeliveryService, error) {
		return nil, nil
	})
	membershipCtor := MembershipConstructor(func(string) fmembership.MembershipService { return nil })

	p := NewFactory(
		eKVS, mKVS, etKVS,
		vaultCtor, ccProv, ledgerCtor, rwsetCtor,
		deliveryCtor, membershipCtor, qsProv, lmProv,
	)
	require.NotNil(t, p)

	assert.Same(t, eKVS, p.envelopeKVS)
	assert.Same(t, mKVS, p.metadataKVS)
	assert.Same(t, etKVS, p.endorserTxKVS)
	assert.NotNil(t, p.newVault)
	assert.Same(t, ccProv, p.channelConfigProvider)
	assert.NotNil(t, p.newLedger)
	assert.NotNil(t, p.newRWSetLoader)
	assert.NotNil(t, p.newDelivery)
	assert.NotNil(t, p.newMembership)
	assert.Same(t, qsProv, p.queryServiceProvider)
	assert.Same(t, lmProv, p.finalityManagerProvider)

	t.Run("nil fields stored cleanly", func(t *testing.T) {
		t.Parallel()
		pNil := NewFactory(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		require.NotNil(t, pNil)
		assert.Nil(t, pNil.envelopeKVS)
		assert.Nil(t, pNil.metadataKVS)
		assert.Nil(t, pNil.endorserTxKVS)
		assert.Nil(t, pNil.newVault)
		assert.Nil(t, pNil.channelConfigProvider)
		assert.Nil(t, pNil.newLedger)
		assert.Nil(t, pNil.newRWSetLoader)
		assert.Nil(t, pNil.newDelivery)
		assert.Nil(t, pNil.newMembership)
		assert.Nil(t, pNil.queryServiceProvider)
		assert.Nil(t, pNil.finalityManagerProvider)
	})
}

// --- Stubs for NewChannel testing ---

type stubVault struct {
	mu sync.Mutex
	fdriver.Vault
	closed   bool
	closeErr error
}

func (*stubVault) Statuses(_ context.Context, _ ...fdriver.TxID) ([]fdriver.TxValidationStatus, error) {
	return nil, nil
}

func (v *stubVault) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.closed = true
	return v.closeErr
}

func (v *stubVault) IsClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

type stubDelivery struct {
	mu sync.Mutex
	network.DeliveryService
	stopped bool
}

func (d *stubDelivery) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = true
}

func (d *stubDelivery) IsStopped() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stopped
}

type stubRWSetLoader struct {
	fdriver.RWSetLoader
}

type stubLedger struct {
	fdriver.Ledger
}

type mockListenerManagerProvider struct {
	mu      sync.Mutex
	manager finality.Manager
	err     error
	calls   int
}

func (m *mockListenerManagerProvider) Manager(string) (finality.Manager, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return m.manager, m.err
}

func (m *mockListenerManagerProvider) Calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

type stubLocalMembership struct {
	fdriver.LocalMembership
}

func (*stubLocalMembership) DefaultSigningIdentity() view.SerializableSigner {
	return nil
}

func newTestNetwork() *stubFNS {
	mockCS := &fdrivermock.ConfigService{}
	mockCS.IsSetStub = func(k string) bool {
		return k == "configMonitor.maxRetries"
	}
	mockCS.GetIntReturns(0)

	return &stubFNS{
		name:            "testnet",
		configService:   mockCS,
		orderingService: &dummyOrdering{},
		localMembership: &stubLocalMembership{},
	}
}

// stubChannelConfigProvider declares the channels in channels; any other channel is not
// configured.
type stubChannelConfigProvider struct {
	channels []string
}

func (p *stubChannelConfigProvider) GetChannelConfig(networkName, channel string) (fdriver.ChannelConfig, error) {
	if slices.Contains(p.channels, channel) {
		return struct{ fdriver.ChannelConfig }{}, nil
	}
	return nil, errors.Errorf("channel [%s] is not configured under fabric.%s.channels", channel, networkName)
}

func defaultTestProvider(
	v *stubVault,
	d *stubDelivery,
	qs queryservice.QueryService,
	lm finality.Manager,
) *factory {
	return NewFactory(
		nil, nil, nil,
		func(string, config.Network, fstore.VaultStore) (fdriver.Vault, error) {
			return v, nil
		},
		&stubChannelConfigProvider{channels: []string{"mychannel"}},
		func(string, fdriver.FabricNetworkService, fdriver.ChaincodeManager) (fdriver.Ledger, error) {
			return &stubLedger{}, nil
		},
		func(string, fdriver.FabricNetworkService, fdriver.EnvelopeService, fdriver.EndorserTransactionService, frwset.RWSetInspector) (fdriver.RWSetLoader, error) {
			return &stubRWSetLoader{}, nil
		},
		func(fdriver.FabricNetworkService, config.Network, string, delivery.Services, fdriver.Ledger, delivery.Vault, fdriver.BlockCallback) (network.DeliveryService, error) {
			return d, nil
		},
		func(string) fmembership.MembershipService {
			return &stubMembershipService{}
		},
		&mockQueryServiceProvider{qs: qs},
		&mockListenerManagerProvider{manager: lm},
	)
}

// --- NewChannel Tests ---

// TestNewChannel_UnconfiguredChannel checks a channel that fabric.<network>.channels does not
// declare fails before any of its parts is built.
func TestNewChannel_UnconfiguredChannel(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	built := false
	p.newVault = func(string, config.Network, fstore.VaultStore) (fdriver.Vault, error) {
		built = true
		return &stubVault{}, nil
	}

	ch, err := p.NewChannel(t.Context(), newTestNetwork(), newTestNetwork().configService, "typo", false)
	require.ErrorContains(t, err, "channel [typo] is not configured under fabric.testnet.channels")
	assert.Nil(t, ch)
	assert.False(t, built, "no part of the channel is built")
}

func TestNewChannel_FailingVault(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	p.newVault = func(string, config.Network, fstore.VaultStore) (fdriver.Vault, error) {
		return nil, assert.AnError
	}

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.ErrorContains(t, err, "failed creating vault for channel [mychannel]")
	assert.Nil(t, ch)
}

func TestNewChannel_FailingRWSetLoader(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	p.newRWSetLoader = func(string, fdriver.FabricNetworkService, fdriver.EnvelopeService, fdriver.EndorserTransactionService, frwset.RWSetInspector) (fdriver.RWSetLoader, error) {
		return nil, assert.AnError
	}

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.ErrorContains(t, err, "failed creating RWSetLoader for channel [mychannel]")
	assert.Nil(t, ch)
}

func TestNewChannel_FailingLedger(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	p.newLedger = func(string, fdriver.FabricNetworkService, fdriver.ChaincodeManager) (fdriver.Ledger, error) {
		return nil, assert.AnError
	}

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.ErrorContains(t, err, "failed creating ledger for channel [mychannel]")
	assert.Nil(t, ch)
}

func TestNewChannel_FailingDelivery(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	p.newDelivery = func(fdriver.FabricNetworkService, config.Network, string, delivery.Services, fdriver.Ledger, delivery.Vault, fdriver.BlockCallback) (network.DeliveryService, error) {
		return nil, assert.AnError
	}

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.ErrorContains(t, err, "failed creating delivery for channel [mychannel]")
	assert.Nil(t, ch)
}

func TestNewChannel_FailingListenerManager(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	lmProv := &mockListenerManagerProvider{err: assert.AnError}
	p.finalityManagerProvider = lmProv

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.NoError(t, err)
	assert.Zero(t, lmProv.Calls())

	const want = "failed creating listener manager of network [testnet] for channel [mychannel]"
	require.ErrorContains(t, ch.Finality().IsFinal(t.Context(), "tx1"), want)
	require.ErrorContains(t, ch.Committer().Start(t.Context()), want)
	assert.Equal(t, 2, lmProv.Calls())

	chImpl, ok := ch.(*channel)
	require.True(t, ok)
	assert.False(t, chImpl.Monitor.IsRunning())
	require.NoError(t, ch.Close())
}

func TestNewChannel_IsFinalBeforeStart(t *testing.T) {
	t.Parallel()

	lm := &mockListenerManager{}
	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, lm)
	lmProv := &mockListenerManagerProvider{manager: lm}
	p.finalityManagerProvider = lmProv

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ch.Close() })
	assert.Zero(t, lmProv.Calls())

	errCh := make(chan error, 1)
	go func() { errCh <- ch.Finality().IsFinal(t.Context(), "tx1") }()
	require.Eventually(t, func() bool { return lm.AddCallsCount() == 1 }, time.Second, time.Millisecond)
	lm.GetAddCall(0).listener.OnStatus(t.Context(), "tx1", fdriver.Valid, "")
	require.NoError(t, <-errCh)

	require.NoError(t, ch.Committer().Start(t.Context()))
	assert.Equal(t, 1, lmProv.Calls())
}

func TestNewChannel_FailingConfigMonitor(t *testing.T) {
	t.Parallel()

	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, &cmock.QueryService{}, &mockListenerManager{})
	p.queryServiceProvider = &mockQueryServiceProvider{err: assert.AnError}

	nw := newTestNetwork()
	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.ErrorContains(t, err, "failed creating channel config monitor for channel [mychannel]")
	assert.Nil(t, ch)
}

func TestNewChannel_SuccessAndClose(t *testing.T) {
	t.Parallel()

	v := &stubVault{}
	d := &stubDelivery{}
	qs := &cmock.QueryService{}
	qs.GetConfigTransactionReturns(nil, assert.AnError)
	lm := &mockListenerManager{}

	p := defaultTestProvider(v, d, qs, lm)
	lmProv := &mockListenerManagerProvider{manager: lm}
	p.finalityManagerProvider = lmProv
	nw := newTestNetwork()

	ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
	require.NoError(t, err)
	require.NotNil(t, ch)
	assert.Equal(t, "mychannel", ch.Name())
	assert.Equal(t, v, ch.Vault())
	assert.NotNil(t, ch.Finality())
	assert.Zero(t, lmProv.Calls())
	assert.Zero(t, qs.GetConfigTransactionCallCount())

	require.NoError(t, ch.Committer().Start(t.Context()))
	assert.Equal(t, 1, lmProv.Calls())
	require.Eventually(t, func() bool { return qs.GetConfigTransactionCallCount() > 0 }, time.Second, time.Millisecond)
	require.Error(t, ch.Committer().Start(t.Context()), "a second Start must not start a second monitor loop")

	// Close the channel and assert resources are released
	require.NoError(t, ch.Close())
	assert.True(t, v.IsClosed())
	assert.True(t, d.IsStopped())

	chImpl, ok := ch.(*channel)
	require.True(t, ok)
	assert.False(t, chImpl.Monitor.IsRunning())
}

// TestNewChannel_NoBlockCommitPath checks that a Chaguar channel never feeds
// delivered blocks to a committer: delivery gets no block callback and is not
// started, and the committer is the finality-only committerService, not the
// Fabric committer whose per-header-type Handlers would process transactions.
func TestNewChannel_NoBlockCommitPath(t *testing.T) {
	t.Parallel()

	qs := &cmock.QueryService{}
	qs.GetConfigTransactionReturns(nil, assert.AnError)
	p := defaultTestProvider(&stubVault{}, &stubDelivery{}, qs, &mockListenerManager{})
	var (
		called   bool
		callback fdriver.BlockCallback
	)
	p.newDelivery = func(_ fdriver.FabricNetworkService, _ config.Network, _ string, _ delivery.Services, _ fdriver.Ledger, _ delivery.Vault, cb fdriver.BlockCallback) (network.DeliveryService, error) {
		called, callback = true, cb
		return &stubDelivery{}, nil
	}

	ch, err := p.NewChannel(t.Context(), newTestNetwork(), newTestNetwork().configService, "mychannel", false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ch.Close() })

	require.True(t, called, "NewChannel must build delivery through newDelivery")
	assert.Nil(t, callback)
	assert.IsType(t, &noopDeliveryService{}, ch.Delivery())
	// stubDelivery embeds a nil DeliveryService, so a forwarded Start would panic.
	require.NoError(t, ch.Delivery().Start(t.Context()))
	assert.IsType(t, &committerService{}, ch.Committer())
}

func TestChannel_Close_ErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("vault close error", func(t *testing.T) {
		t.Parallel()

		v := &stubVault{closeErr: errors.New("vault close failure")}
		d := &stubDelivery{}
		qs := &cmock.QueryService{}
		qs.GetConfigTransactionReturns(nil, assert.AnError)
		lm := &mockListenerManager{}

		p := defaultTestProvider(v, d, qs, lm)
		nw := newTestNetwork()

		ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
		require.NoError(t, err)

		err = ch.Close()
		require.ErrorContains(t, err, "vault close failure")
		assert.True(t, v.IsClosed())
		assert.True(t, d.IsStopped())
	})

	t.Run("never started", func(t *testing.T) {
		t.Parallel()

		v := &stubVault{}
		d := &stubDelivery{}
		qs := &cmock.QueryService{}
		qs.GetConfigTransactionReturns(nil, assert.AnError)
		lm := &mockListenerManager{}

		p := defaultTestProvider(v, d, qs, lm)
		nw := newTestNetwork()

		ch, err := p.NewChannel(t.Context(), nw, nw.configService, "mychannel", false)
		require.NoError(t, err)

		require.NoError(t, ch.Close())
		assert.True(t, v.IsClosed())
		assert.True(t, d.IsStopped())
	})
}
