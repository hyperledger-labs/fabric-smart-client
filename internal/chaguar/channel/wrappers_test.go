/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality"
	finalitymock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality/mock"
	cmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	fmembership "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ordering"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/ledger"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// mockListenerManager records AddFinalityListener and RemoveFinalityListener calls safely across goroutines.
type mockListenerManager struct {
	mu          sync.Mutex
	addCalls    []addFinalityListenerCall
	removeCalls []removeFinalityListenerCall
	addErr      error
	removeErr   error
}

type addFinalityListenerCall struct {
	txID     string
	listener driver.FinalityListener
}

type removeFinalityListenerCall struct {
	txID     string
	listener driver.FinalityListener
}

func (m *mockListenerManager) AddFinalityListener(_ context.Context, txID driver.TxID, listener driver.FinalityListener) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addCalls = append(m.addCalls, addFinalityListenerCall{txID: txID, listener: listener})
	return m.addErr
}

func (m *mockListenerManager) RemoveFinalityListener(_ context.Context, txID driver.TxID, listener driver.FinalityListener) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removeCalls = append(m.removeCalls, removeFinalityListenerCall{txID: txID, listener: listener})
	return m.removeErr
}

func (m *mockListenerManager) AddCallsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.addCalls)
}

func (m *mockListenerManager) RemoveCallsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.removeCalls)
}

func (m *mockListenerManager) GetAddCall(i int) addFinalityListenerCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addCalls[i]
}

func (m *mockListenerManager) GetRemoveCall(i int) removeFinalityListenerCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.removeCalls[i]
}

// --- fakeVault tests ---

func TestFakeVault_GetLastTxID(t *testing.T) {
	t.Parallel()
	v := &fakeVault{}
	txID, err := v.GetLastTxID(t.Context())
	require.NoError(t, err)
	assert.Empty(t, txID)
}

func TestFakeVault_GetLastBlock(t *testing.T) {
	t.Parallel()
	v := &fakeVault{}
	block, err := v.GetLastBlock(t.Context())
	require.NoError(t, err)
	assert.Equal(t, uint64(0), block)
}

// --- noopDeliveryService tests ---

func TestNoopDeliveryService_Start(t *testing.T) {
	t.Parallel()
	s := &noopDeliveryService{}
	require.NoError(t, s.Start(t.Context()))
}

// --- finalityListener tests ---

func TestFinalityListener_OnStatus(t *testing.T) {
	t.Parallel()

	var calledCtx context.Context
	var calledTxID string
	var calledStatus driver.ValidationCode
	var calledMsg string

	l := &finalityListener{
		onStatusFunc: func(ctx context.Context, txID string, status driver.ValidationCode, statusMessage string) {
			calledCtx = ctx
			calledTxID = txID
			calledStatus = status
			calledMsg = statusMessage
		},
	}

	ctx := t.Context()
	l.OnStatus(ctx, "tx1", driver.Valid, "ok")

	assert.Equal(t, ctx, calledCtx)
	assert.Equal(t, "tx1", calledTxID)
	assert.Equal(t, driver.Valid, calledStatus)
	assert.Equal(t, "ok", calledMsg)
}

// --- finalityServiceAdapter tests ---

func TestFinalityServiceAdapter_IsFinal_Valid(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-valid")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	listener.OnStatus(ctx, "tx-valid", driver.Valid, "committed")

	err := <-errCh
	require.NoError(t, err)
	assert.Equal(t, 1, mgr.RemoveCallsCount())
}

func TestFinalityServiceAdapter_IsFinal_Invalid(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-invalid")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	listener.OnStatus(ctx, "tx-invalid", driver.Invalid, "mvcc conflict")

	err := <-errCh
	require.ErrorIs(t, err, driver.ErrTransactionInvalid)
	require.ErrorContains(t, err, "transaction [tx-invalid] is invalid: mvcc conflict")
}

// A later copy of a committed transaction is rejected as a duplicate under the
// same txID, so a duplicate is no sign that the transaction failed.
func TestFinalityServiceAdapter_IsFinal_Duplicate(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-dup")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	listener.OnStatus(ctx, "tx-dup", driver.Invalid, committerpb.Status_REJECTED_DUPLICATE_TX_ID.String())

	err := <-errCh
	require.ErrorContains(t, err, "transaction [tx-dup] is invalid: REJECTED_DUPLICATE_TX_ID")
	require.NotErrorIs(t, err, driver.ErrTransactionInvalid)
}

// A transaction already final is answered from the vault, whose status is the
// one the committer stored for the txID: that of its first envelope, never a
// duplicate. The vault names the committer's status, so the adapter treats it
// as it treats a notification.
func TestFinalityServiceAdapter_IsFinal_ResolvedFromVault(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		status      committerpb.Status
		wantInvalid bool
	}{
		{committerpb.Status_ABORTED_MVCC_CONFLICT, true},
		{committerpb.Status_REJECTED_DUPLICATE_TX_ID, false},
	} {
		t.Run(tc.status.String(), func(t *testing.T) {
			t.Parallel()
			qs := &cmock.QueryService{}
			qs.GetTransactionStatusesReturns(map[string]int32{"tx-final": int32(tc.status)}, nil)
			adapter := &finalityServiceAdapter{
				manager: holderOf[finality.Manager](finalityimpl.NewResolvingListenerManager(&mockListenerManager{}, vault.NewVault(qs, nil))),
			}

			err := adapter.IsFinal(t.Context(), "tx-final")
			require.ErrorContains(t, err, "transaction [tx-final] is invalid: "+tc.status.String())
			if tc.wantInvalid {
				require.ErrorIs(t, err, driver.ErrTransactionInvalid)
			} else {
				require.NotErrorIs(t, err, driver.ErrTransactionInvalid)
			}
		})
	}
}

func TestFinalityServiceAdapter_IsFinal_Unknown(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-unknown")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	listener.OnStatus(ctx, "tx-unknown", driver.Unknown, "timeout")

	err := <-errCh
	require.ErrorContains(t, err, "status is unknown")
	require.NotErrorIs(t, err, driver.ErrTransactionInvalid)
}

func TestFinalityServiceAdapter_IsFinal_UnexpectedStatus(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-unexpected")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	listener.OnStatus(ctx, "tx-unexpected", 999, "weird")

	err := <-errCh
	require.ErrorContains(t, err, "unexpected status 999")
}

func TestFinalityServiceAdapter_IsFinal_AddListenerError(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{addErr: assert.AnError}
	adapter := adapterFor(mgr)

	err := adapter.IsFinal(t.Context(), "tx-err")
	require.ErrorContains(t, err, "failed to add finality listener")
}

func TestFinalityServiceAdapter_IsFinal_ContextCancelled(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	err := adapter.IsFinal(ctx, "tx-cancel")
	require.ErrorContains(t, err, "context cancelled")
}

func TestFinalityServiceAdapter_IsFinal_RemoveListenerError(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{removeErr: assert.AnError}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-rm-err")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	mgr.GetAddCall(0).listener.OnStatus(ctx, "tx-rm-err", driver.Valid, "ok")

	err := <-errCh
	require.NoError(t, err)
	assert.Equal(t, 1, mgr.RemoveCallsCount())
}

func TestFinalityServiceAdapter_IsFinal_DoubleNotification(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	adapter := adapterFor(mgr)

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.IsFinal(ctx, "tx-double")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	listener := mgr.GetAddCall(0).listener

	// Call OnStatus twice to hit the default branch of select { case done <- ...: default: }
	listener.OnStatus(ctx, "tx-double", driver.Valid, "first")
	listener.OnStatus(ctx, "tx-double", driver.Valid, "second")

	err := <-errCh
	require.NoError(t, err)
}

// --- committerService tests ---

func TestCommitterService_Delegating_Methods(t *testing.T) {
	t.Parallel()
	cs := &committerService{}

	ctx := t.Context()

	require.NoError(t, cs.ReloadConfigTransactions(ctx))
	require.NoError(t, cs.Commit(ctx, &cb.Block{}))
	require.NoError(t, cs.Start(ctx))
	require.NoError(t, cs.ProcessNamespace())
}

func TestFinalityServiceAdapter_Get_RetriesUntilSuccess(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	calls := 0
	adapter := &finalityServiceAdapter{manager: lazy.NewHolder(func() (finality.Manager, error) {
		calls++
		if calls == 1 {
			return nil, assert.AnError
		}
		return mgr, nil
	}, nil)}

	require.ErrorIs(t, adapter.IsFinal(t.Context(), "tx1"), assert.AnError)
	m, err := adapter.get()
	require.NoError(t, err)
	assert.Same(t, mgr, m)
	_, err = adapter.get()
	require.NoError(t, err)
	assert.Equal(t, 2, calls)
}

func TestCommitterService_Listeners_ManagerError(t *testing.T) {
	t.Parallel()
	fs := &finalityServiceAdapter{manager: lazy.NewHolder(func() (finality.Manager, error) { return nil, assert.AnError }, nil)}
	cs := &committerService{finalityService: fs}
	require.ErrorIs(t, cs.AddFinalityListener(t.Context(), "tx1", nil), assert.AnError)
	require.ErrorIs(t, cs.RemoveFinalityListener(t.Context(), "tx1", nil), assert.AnError)
	require.ErrorIs(t, cs.Start(t.Context()), assert.AnError)
}

func TestCommitterService_IsFinal_NilFinalityService(t *testing.T) {
	t.Parallel()
	cs := &committerService{finalityService: nil}
	require.NoError(t, cs.IsFinal(t.Context(), "tx1"))
}

func TestCommitterService_IsFinal_WithFinalityService(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	fs := adapterFor(mgr)
	cs := &committerService{finalityService: fs}

	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() {
		errCh <- cs.IsFinal(ctx, "tx-cs")
	}()

	require.Eventually(t, func() bool { return mgr.AddCallsCount() == 1 }, 100*time.Millisecond, time.Millisecond)
	mgr.GetAddCall(0).listener.OnStatus(ctx, "tx-cs", driver.Valid, "ok")

	require.NoError(t, <-errCh)
}

func TestCommitterService_AddFinalityListener_NilService(t *testing.T) {
	t.Parallel()
	cs := &committerService{finalityService: nil}
	require.NoError(t, cs.AddFinalityListener(t.Context(), "tx1", nil))
}

func TestCommitterService_AddFinalityListener_WithAdapter(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	fs := adapterFor(mgr)
	cs := &committerService{finalityService: fs}

	require.NoError(t, cs.AddFinalityListener(t.Context(), "tx-add", nil))
	require.Equal(t, 1, mgr.AddCallsCount())
	assert.Equal(t, "tx-add", mgr.GetAddCall(0).txID)
}

func TestCommitterService_RemoveFinalityListener_NilService(t *testing.T) {
	t.Parallel()
	cs := &committerService{finalityService: nil}
	require.NoError(t, cs.RemoveFinalityListener(t.Context(), "tx1", nil))
}

func TestCommitterService_RemoveFinalityListener_WithAdapter(t *testing.T) {
	t.Parallel()
	mgr := &mockListenerManager{}
	fs := adapterFor(mgr)
	cs := &committerService{finalityService: fs}

	require.NoError(t, cs.RemoveFinalityListener(t.Context(), "tx-rm", nil))
	require.Equal(t, 1, mgr.RemoveCallsCount())
	assert.Equal(t, "tx-rm", mgr.GetRemoveCall(0).txID)
}

func TestCommitterService_AddFinalityListener_NonAdapterFinality(t *testing.T) {
	t.Parallel()
	cs := &committerService{finalityService: &plainFinality{}}
	require.NoError(t, cs.AddFinalityListener(t.Context(), "tx1", nil))
}

func TestCommitterService_RemoveFinalityListener_NonAdapterFinality(t *testing.T) {
	t.Parallel()
	cs := &committerService{finalityService: &plainFinality{}}
	require.NoError(t, cs.RemoveFinalityListener(t.Context(), "tx1", nil))
}

// plainFinality is a dummy Finality implementation for testing the non-adapter path.
type plainFinality struct{}

func (*plainFinality) IsFinal(context.Context, string) error { return nil }

// --- orderingServiceAdapter tests ---

func TestOrderingServiceAdapter_Configure_NotOrderingService(t *testing.T) {
	t.Parallel()
	adapter := &orderingServiceAdapter{os: &dummyOrdering{}}
	err := adapter.Configure("raft", nil)
	require.ErrorContains(t, err, "ordering service is not an *ordering.ChannelConfigMonitor")
}

func TestOrderingServiceAdapter_Configure_WithOrderingService(t *testing.T) {
	t.Parallel()

	mockCS := &fdrivermock.ConfigService{}
	mockCS.OrdererConnectionPoolSizeReturns(1)
	mockCS.NetworkNameReturns("testnet")
	mockCS.SetConfigOrderersReturns(nil)

	svc := ordering.NewService(nil, nil, mockCS, nil, dummyServices{})
	adapter := &orderingServiceAdapter{os: svc}

	// 1. "arma" consensus type translates to BFT
	err := adapter.Configure(armaConsensusType, nil)
	require.NoError(t, err)

	// 2. Passthrough for supported consensus types (e.g. Raft)
	err = adapter.Configure(ordering.Raft, nil)
	require.NoError(t, err)

	// 3. Unsupported consensus type fails
	err = adapter.Configure("unsupported_type", nil)
	require.ErrorContains(t, err, "failed to set consensus type")
}

// dummyOrdering implements fdriver.Ordering but is not *ordering.Service.
type dummyOrdering struct{}

func (*dummyOrdering) Broadcast(context.Context, any) error { return nil }
func (*dummyOrdering) SetConsensusType(string) error        { return nil }

type dummyServices struct{}

func (dummyServices) OrdererClient(_ grpcconn.ConnectionConfig) (peerclient.OrdererClient, error) {
	return nil, nil
}

// --- newChannelConfigMonitor tests ---

type mockQueryServiceProvider struct {
	mu  sync.Mutex
	qs  queryservice.QueryService
	err error
}

func (m *mockQueryServiceProvider) Get(string) (queryservice.QueryService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.qs, m.err
}

type stubMembershipService struct {
	fmembership.MembershipService
}

func (*stubMembershipService) Update(*cb.Envelope) error { return nil }

func (*stubMembershipService) UpdateWith(*cb.Envelope, config.Network, func(string, []*grpcconn.ConnectionConfig) error) error {
	return nil
}

func (*stubMembershipService) OrdererConfig(config.Network) (string, []*grpcconn.ConnectionConfig, error) {
	return "", nil, nil
}

type stubFNS struct {
	driver.FabricNetworkService
	name            string
	configService   config.Network
	orderingService driver.Ordering
	localMembership driver.LocalMembership
}

func (s *stubFNS) Name() string                            { return s.name }
func (s *stubFNS) ConfigService() driver.ConfigService     { return s.configService }
func (s *stubFNS) OrderingService() driver.Ordering        { return s.orderingService }
func (s *stubFNS) LocalMembership() driver.LocalMembership { return s.localMembership }

func TestNewChannelConfigMonitor_NoLedger(t *testing.T) {
	t.Parallel()

	nw := &stubFNS{name: "testnet", configService: &fdrivermock.ConfigService{}, orderingService: &dummyOrdering{}}
	qsProvider := &mockQueryServiceProvider{qs: &cmock.QueryService{}}

	monitor, err := newChannelConfigMonitor(nw, nw.configService, "mychannel", &stubMembershipService{}, qsProvider, nil)
	require.ErrorContains(t, err, "no ledger for channel [mychannel]")
	assert.Nil(t, monitor)
}

func TestNewChannelConfigMonitor_QueryServiceError(t *testing.T) {
	t.Parallel()

	qsProvider := &mockQueryServiceProvider{err: assert.AnError}
	nw := &stubFNS{name: "testnet"}
	memService := &stubMembershipService{}

	monitor, err := newChannelConfigMonitor(nw, nw.configService, "mychannel", memService, qsProvider, nil)
	require.ErrorContains(t, err, "failed to get query service for network [testnet]")
	assert.Nil(t, monitor)
}

func TestNewChannelConfigMonitor_NewConfigError(t *testing.T) {
	t.Parallel()

	mockCS := &fdrivermock.ConfigService{}
	mockCS.IsSetStub = func(k string) bool {
		return k == "configMonitor.pollInterval"
	}
	mockCS.GetDurationReturns(-1 * time.Second) // pollInterval <= 0 invalidates config

	qsProvider := &mockQueryServiceProvider{qs: &cmock.QueryService{}}
	nw := &stubFNS{
		name:          "testnet",
		configService: mockCS,
	}
	memService := &stubMembershipService{}

	monitor, err := newChannelConfigMonitor(nw, nw.configService, "mychannel", memService, qsProvider, nil)
	require.ErrorContains(t, err, "failed to create channel config monitor config")
	assert.Nil(t, monitor)
}

func TestNewChannelConfigMonitor_NewMonitorError(t *testing.T) {
	t.Parallel()

	mockCS := &fdrivermock.ConfigService{}
	qsProvider := &mockQueryServiceProvider{qs: &cmock.QueryService{}}
	nw := &stubFNS{
		name:            "testnet",
		configService:   mockCS,
		orderingService: &dummyOrdering{},
	}
	memService := &stubMembershipService{}

	// Channel name empty causes NewChannelConfigMonitor to fail
	monitor, err := newChannelConfigMonitor(nw, nw.configService, "", memService, qsProvider, &stubLedger{})
	require.ErrorContains(t, err, "failed to create channel config monitor for channel []")
	assert.Nil(t, monitor)
}

func TestNewChannelConfigMonitor_NotStarted(t *testing.T) {
	t.Parallel()

	mockCS := &fdrivermock.ConfigService{}
	mockCS.IsSetStub = func(k string) bool {
		return k == "configMonitor.maxRetries"
	}
	mockCS.GetIntReturns(0)

	mockQS := &cmock.QueryService{}
	mockQS.GetConfigTransactionReturns(nil, assert.AnError)

	qsProvider := &mockQueryServiceProvider{qs: mockQS}
	nw := &stubFNS{
		name:            "testnet",
		configService:   mockCS,
		orderingService: &dummyOrdering{},
	}
	memService := &stubMembershipService{}

	monitor, err := newChannelConfigMonitor(nw, nw.configService, "mychannel", memService, qsProvider, &stubLedger{})
	require.NoError(t, err)
	require.NotNil(t, monitor)
	assert.False(t, monitor.IsRunning())
	assert.Zero(t, mockQS.GetConfigTransactionCallCount())
}

// --- ResolvingListenerManager compile-time check ---

var _ finality.Manager = (*mockListenerManager)(nil)

// holderOf returns a holder that already has v.
func holderOf[V any](v V) lazy.Holder[V] {
	return lazy.NewHolder(func() (V, error) { return v, nil }, nil)
}

// adapterFor returns an adapter whose manager is m.
func adapterFor(m finality.Manager) *finalityServiceAdapter {
	return &finalityServiceAdapter{manager: holderOf(m)}
}

// TestLedgerAdapterKeepsTheBlockMetadata pins what the config monitor relies on:
// a block from the Chaguar ledger hands over its metadata, which driver.Block
// does not expose.
func TestLedgerAdapterKeepsTheBlockMetadata(t *testing.T) {
	t.Parallel()
	raw := &cb.Block{
		Header:   &cb.BlockHeader{Number: 4},
		Data:     &cb.BlockData{Data: [][]byte{[]byte("tx")}},
		Metadata: &cb.BlockMetadata{Metadata: [][]byte{[]byte("signatures")}},
	}
	client := &finalitymock.SidecarServiceClient{}
	client.GetBlockByNumberReturns(raw, nil)
	client.GetBlockchainInfoReturns(&cb.BlockchainInfo{Height: 5}, nil)
	a := &ledgerAdapter{ledger: ledger.NewWithClientFactory(func(*grpc.ClientConn) (committerpb.SidecarServiceClient, *grpc.ClientConn, error) {
		return client, nil, nil
	}, &cmock.QueryService{})}

	height, err := a.Height(t.Context())
	require.NoError(t, err)
	assert.Equal(t, uint64(5), height)

	got, err := a.GetBlockByNumber(t.Context(), 4)
	require.NoError(t, err)
	assert.True(t, proto.Equal(raw, got))
}
