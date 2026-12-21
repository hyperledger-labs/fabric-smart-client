/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package delivery

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/cache"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

const (
	testBlockNumber        driver.BlockNum = 7
	testListenerBufferSize                 = 4
	testListenerTimeout                    = 2 * time.Second
)

func TestAddEventListenerInvokesImmediatelyForCachedEvent(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	manager.events.Put("tx1", testEvent{id: "tx1"})

	listener := newTestListener("listener-1")
	err := manager.AddEventListener("tx1", listener)
	require.NoError(t, err)

	require.Equal(t, "tx1", waitForEvent(t, listener.calls).ID())
	_, ok := manager.listeners.Get("tx1")
	require.False(t, ok)
}

func TestAddPermanentEventListenerInvokesImmediatelyForCachedEvent(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	manager.events.Put("tx1", testEvent{id: "tx1"})

	listener := newTestListener("listener-1")
	err := manager.AddPermanentEventListener("tx1", listener)
	require.NoError(t, err)

	require.Equal(t, "tx1", waitForEvent(t, listener.calls).ID())
	require.Len(t, manager.permanentListeners["tx1"], 1)
}

// TestRemoveEventListenerRemovesMatchingListener verifies that removing one of
// two registered listeners leaves exactly one listener registered, and that
// removing the remaining listener succeeds while a subsequent removal of the
// same listener returns an error. The assertions are expressed entirely through
// the public API so the test is not coupled to the internal cache layout.
func TestRemoveEventListenerRemovesMatchingListener(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	listenerOne := newTestListener("listener-1")
	listenerTwo := newTestListener("listener-2")

	require.NoError(t, manager.AddEventListener("tx1", listenerOne))
	require.NoError(t, manager.AddEventListener("tx1", listenerTwo))

	// Remove listenerOne — the slot still holds listenerTwo, so removal succeeds.
	require.NoError(t, manager.RemoveEventListener("tx1", listenerOne))

	// listenerTwo is still registered — removing it should succeed.
	require.NoError(t, manager.RemoveEventListener("tx1", listenerTwo))

	// The slot is now empty — a second attempt to remove listenerTwo must fail.
	err := manager.RemoveEventListener("tx1", listenerTwo)
	require.ErrorContains(t, err, "could not find listener [")
	require.ErrorContains(t, err, "listener-2")
	require.ErrorContains(t, err, "in eventID [tx1]")
}

func TestRemoveEventListenerReturnsErrorWhenMissing(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)

	err := manager.RemoveEventListener("tx1", newTestListener("listener-1"))
	require.ErrorContains(t, err, "could not find listener [")
	require.ErrorContains(t, err, "listener-1")
	require.ErrorContains(t, err, "in eventID [tx1]")
}

// TestRemoveEventListenerAfterListenerAlreadyInvoked verifies that calling
// RemoveEventListener for a listener that was already invoked and cleaned up by
// onBlock returns an error. This mirrors the realistic scenario where a caller
// tries to cancel a subscription after the corresponding transaction has already
// reached finality.
func TestRemoveEventListenerAfterListenerAlreadyInvoked(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	listener := newTestListener("listener-1")

	require.NoError(t, manager.AddEventListener("tx1", listener))

	// Simulate onBlock processing the transaction and invoking the listener.
	manager.mapper = &parallelBlockMapper[testEvent]{
		logger: manager.logger,
		cap:    1,
		mapper: staticMapper{
			eventsByTx: []map[vstore.Namespace]testEvent{
				{"ns1": {id: "tx1"}},
			},
		},
	}
	manager.onBlock(context.Background(), &cb.Block{
		Header:   &cb.BlockHeader{Number: testBlockNumber},
		Data:     &cb.BlockData{Data: [][]byte{[]byte("tx-1")}},
		Metadata: &cb.BlockMetadata{},
	})

	// Wait for the listener to be invoked so we know onBlock has completed.
	require.Equal(t, "tx1", waitForEvent(t, listener.calls).ID())

	// At this point, onBlock has already removed the listener from the internal
	// map. A subsequent RemoveEventListener call must return an error because
	// there is nothing left to remove.
	err := manager.RemoveEventListener("tx1", listener)
	require.ErrorContains(t, err, "could not find listener [")
	require.ErrorContains(t, err, "listener-1")
	require.ErrorContains(t, err, "in eventID [tx1]")
}

func TestOnBlockInvokesTransientAndPermanentListenersAndCachesEvent(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	transient := newTestListener("transient")
	permanent := newTestListener("permanent")

	require.NoError(t, manager.AddEventListener("tx1", transient))
	require.NoError(t, manager.AddPermanentEventListener("tx1", permanent))

	manager.mapper = &parallelBlockMapper[testEvent]{
		logger: manager.logger,
		cap:    1,
		mapper: staticMapper{
			eventsByTx: []map[vstore.Namespace]testEvent{
				{
					"ns1": {id: "tx1"},
				},
			},
		},
	}

	manager.onBlock(context.Background(), &cb.Block{
		Header:   &cb.BlockHeader{Number: testBlockNumber},
		Data:     &cb.BlockData{Data: [][]byte{[]byte("tx-1")}},
		Metadata: &cb.BlockMetadata{},
	})

	require.Equal(t, "tx1", waitForEvent(t, transient.calls).ID())
	require.Equal(t, "tx1", waitForEvent(t, permanent.calls).ID())
	require.Equal(t, testBlockNumber, manager.lastBlockNum.Load())

	event, ok := manager.events.Get("tx1")
	require.True(t, ok)
	require.Equal(t, testEvent{id: "tx1"}, event)

	_, ok = manager.listeners.Get("tx1")
	require.False(t, ok)
	require.Len(t, manager.permanentListeners["tx1"], 1)
}

func TestNewListenerManagerStartsDeliveryAndRegistersListenersCache(t *testing.T) {
	t.Parallel()

	delivery := &recordingDelivery{called: make(chan driver.BlockCallback, 1)}
	manager, err := NewListenerManager[testEvent](
		t.Context(),
		testLogger(t),
		ListenerManagerConfig{
			ListenerTimeout: testListenerTimeout,
		},
		delivery,
		&staticQueryService{},
		nil,
		staticMapper{},
	)
	require.NoError(t, err)

	callback := waitForCallback(t, delivery.called)
	require.NotNil(t, callback)
	require.NotNil(t, manager.listeners)
	require.NotNil(t, manager.events)
}

func TestNewListenerManagerSequentialFromConfig(t *testing.T) {
	t.Parallel()
	for _, sequential := range []bool{false, true} {
		delivery := &recordingDelivery{called: make(chan driver.BlockCallback, 1)}
		manager, err := NewListenerManager[testEvent](
			t.Context(),
			testLogger(t),
			ListenerManagerConfig{Sequential: sequential},
			delivery,
			&staticQueryService{},
			nil,
			staticMapper{},
		)
		require.NoError(t, err)
		waitForCallback(t, delivery.called)
		require.Equal(t, sequential, manager.sequential)
	}
}

func TestNewBlockCallbackKeepsDeliveryRunningWhenMappingFails(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	manager.mapper = &parallelBlockMapper[testEvent]{
		logger: manager.logger,
		cap:    1,
		mapper: staticMapper{err: errors.New("boom")},
	}

	stop, err := manager.newBlockCallback()(context.Background(), &cb.Block{
		Header:   &cb.BlockHeader{Number: testBlockNumber},
		Data:     &cb.BlockData{Data: [][]byte{[]byte("tx-1")}},
		Metadata: &cb.BlockMetadata{},
	})
	require.False(t, stop)
	require.NoError(t, err)
}

func TestNewBlockCallbackWithParallelProcessingDoesNotBubbleErrors(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	manager.blockProcessingParallelism = 2
	manager.mapper = &parallelBlockMapper[testEvent]{
		logger: manager.logger,
		cap:    1,
		mapper: staticMapper{err: errors.New("boom")},
	}

	stop, err := manager.newBlockCallback()(context.Background(), &cb.Block{
		Header:   &cb.BlockHeader{Number: testBlockNumber},
		Data:     &cb.BlockData{Data: [][]byte{[]byte("tx-1")}},
		Metadata: &cb.BlockMetadata{},
	})
	require.False(t, stop)
	require.NoError(t, err)
}

func TestFetchTxsNotifiesEvictedListeners(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		manager := newTestListenerManager(t)
		listener := newTestListener("listener-1")
		evicted := map[EventID][]ListenerEntry[testEvent]{"tx1": {listener}}
		service := &staticQueryService{events: []testEvent{{id: "tx1"}}}

		manager.fetchTxs(testBlockNumber, evicted, service)
		synctest.Wait()

		require.Equal(t, "tx1", (<-listener.calls).ID())
		require.Equal(t, testBlockNumber, service.startingBlock)
		_, ok := manager.listeners.Get("tx1")
		require.False(t, ok, "listener registered again although the lookup found its event")
		require.Empty(t, manager.inflight)
	})
}

func TestListenerManagerRegistersListenersTheLookupDidNotFindAgain(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		delivery := &recordingDelivery{called: make(chan driver.BlockCallback, 1)}
		service := &staticQueryService{events: []testEvent{{id: "tx1"}}}
		manager, err := NewListenerManager[testEvent](
			t.Context(),
			testLogger(t),
			ListenerManagerConfig{Sequential: true, ListenerTimeout: testListenerTimeout},
			delivery,
			service,
			nil,
			txIDMapper{},
		)
		require.NoError(t, err)
		callback := <-delivery.called
		found, missing := newTestListener("found"), newTestListener("missing")
		require.NoError(t, manager.AddEventListener("tx1", found))
		require.NoError(t, manager.AddEventListener("tx2", missing))

		// The first tick evicts both listeners; the lookup finds only tx1.
		time.Sleep(testListenerTimeout)
		synctest.Wait()

		require.Equal(t, "tx1", (<-found.calls).ID())
		require.Len(t, service.evictedLookups, 2)
		manager.mu.RLock()
		_, ok := manager.listeners.Get("tx2")
		manager.mu.RUnlock()
		require.True(t, ok, "listener of tx2 not registered again")

		_, err = callback(t.Context(), newBlock(1, "tx2"))
		require.NoError(t, err)
		require.Equal(t, "tx2", (<-missing.calls).ID())
	})
}

func TestRemoveEventListenerDuringLookup(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		manager := newTestListenerManager(t)
		listener := newTestListener("listener-1")
		evicted := map[EventID][]ListenerEntry[testEvent]{"tx1": {listener}}
		service := &blockingQueryService{release: make(chan struct{})}

		manager.fetchTxs(testBlockNumber, evicted, service)
		synctest.Wait()

		require.NoError(t, manager.RemoveEventListener("tx1", listener))
		close(service.release)
		synctest.Wait()

		_, ok := manager.listeners.Get("tx1")
		require.False(t, ok, "removed listener registered again")
		require.Empty(t, manager.inflight)
	})
}

func TestParallelBlockMapperMapSkipsRejectedTransactions(t *testing.T) {
	t.Parallel()

	mapper := &parallelBlockMapper[testEvent]{
		logger: testLogger(t),
		cap:    2,
		mapper: txIDMapper{},
	}

	events := mapper.Map(context.Background(), newBlock(testBlockNumber, "tx1", rejectedTx, "tx2"))
	require.Equal(t, []map[vstore.Namespace]testEvent{
		{"ns": {id: "tx1"}},
		nil,
		{"ns": {id: "tx2"}},
	}, events)
}

// TestListenerManagerSkipsRejectedTransaction verifies that a transaction the
// mapper rejects neither stops delivery nor hides the other transactions of
// its block.
func TestListenerManagerSkipsRejectedTransaction(t *testing.T) {
	t.Parallel()

	manager, callback := newDeliveredListenerManager(t)
	sameBlock := newTestListener("same-block")
	nextBlock := newTestListener("next-block")
	require.NoError(t, manager.AddEventListener("tx1", sameBlock))
	require.NoError(t, manager.AddEventListener("tx2", nextBlock))

	stop, err := callback(context.Background(), newBlock(1, rejectedTx, "tx1"))
	require.False(t, stop)
	require.NoError(t, err)
	require.Equal(t, "tx1", waitForEvent(t, sameBlock.calls).ID())

	stop, err = callback(context.Background(), newBlock(2, "tx2"))
	require.False(t, stop)
	require.NoError(t, err)
	require.Equal(t, "tx2", waitForEvent(t, nextBlock.calls).ID())
}

func TestRemoveEventListenerRemovesPermanentListener(t *testing.T) {
	t.Parallel()

	manager, callback := newDeliveredListenerManager(t)
	permanent := newTestListener("permanent")
	require.NoError(t, manager.AddPermanentEventListener("tx1", permanent))

	_, err := callback(context.Background(), newBlock(1, "tx1"))
	require.NoError(t, err)
	require.Equal(t, "tx1", waitForEvent(t, permanent.calls).ID())

	require.NoError(t, manager.RemoveEventListener("tx1", permanent))
	require.ErrorContains(t, manager.RemoveEventListener("tx1", permanent), "could not find listener [")

	_, err = callback(context.Background(), newBlock(2, "tx1"))
	require.NoError(t, err)
	require.Empty(t, permanent.calls)
}

func TestRemoveEventListenerReturnsErrorWhenNoListenerMatches(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	require.NoError(t, manager.AddEventListener("tx1", newTestListener("listener-1")))

	err := manager.RemoveEventListener("tx1", newTestListener("listener-2"))
	require.ErrorContains(t, err, "could not find listener [")
	require.ErrorContains(t, err, "in eventID [tx1]")
}

func TestRemoveEventListenerRemovesAdjacentEqualListeners(t *testing.T) {
	t.Parallel()

	manager := newTestListenerManager(t)
	listener := newTestListener("listener-1")
	require.NoError(t, manager.AddEventListener("tx1", listener))
	require.NoError(t, manager.AddEventListener("tx1", listener))
	require.NoError(t, manager.AddPermanentEventListener("tx1", listener))
	require.NoError(t, manager.AddPermanentEventListener("tx1", listener))

	require.NoError(t, manager.RemoveEventListener("tx1", listener))

	_, ok := manager.listeners.Get("tx1")
	require.False(t, ok)
	require.Empty(t, manager.permanentListeners["tx1"])
}

// TestRequeueNotifiesListenerOfEventCommittedDuringLookup covers a
// transaction committed by a block while its lookup runs: the lookup misses it,
// and the listener, which the block could not reach, is notified from the
// events cache when it is registered again instead of waiting for a later
// block.
func TestRequeueNotifiesListenerOfEventCommittedDuringLookup(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		manager := newTestListenerManager(t)
		manager.mapper = &parallelBlockMapper[testEvent]{logger: manager.logger, cap: 1, mapper: txIDMapper{}}
		listener := newTestListener("listener-1")
		lookup := &blockingQueryService{release: make(chan struct{})}

		manager.fetchTxs(testBlockNumber, map[EventID][]ListenerEntry[testEvent]{"tx1": {listener}}, lookup)
		synctest.Wait()
		manager.onBlock(t.Context(), newBlock(testBlockNumber+1, "tx1"))
		require.Empty(t, listener.calls, "block reached a listener in flight")

		close(lookup.release)
		synctest.Wait()

		select {
		case event := <-listener.calls:
			require.Equal(t, "tx1", event.ID())
		default:
			t.Fatal("listener not notified from the events cache")
		}
		_, ok := manager.listeners.Get("tx1")
		require.False(t, ok, "listener registered although its event is cached")
		require.Empty(t, manager.inflight)
	})
}

// TestOverlappingLookupsKeepTheirOwnListeners covers a listener removed during
// its lookup and an Equals one added for the same ID that times out into a
// second lookup: the first lookup finding the ID must not take the second
// lookup's listener, which is registered again when the second finds nothing.
func TestOverlappingLookupsKeepTheirOwnListeners(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		manager := newTestListenerManager(t)
		first, second := newTestListener("listener"), newTestListener("listener")
		lookupA := &blockingQueryService{release: make(chan struct{}), events: []testEvent{{id: "tx1"}}}
		lookupB := &blockingQueryService{release: make(chan struct{})}

		manager.fetchTxs(testBlockNumber, map[EventID][]ListenerEntry[testEvent]{"tx1": {first}}, lookupA)
		synctest.Wait()
		require.NoError(t, manager.RemoveEventListener("tx1", first))
		manager.fetchTxs(testBlockNumber, map[EventID][]ListenerEntry[testEvent]{"tx1": {second}}, lookupB)
		synctest.Wait()

		close(lookupA.release)
		synctest.Wait()
		close(lookupB.release)
		synctest.Wait()

		listeners, ok := manager.listeners.Get("tx1")
		require.True(t, ok, "listener of the second lookup lost")
		require.Len(t, listeners, 1)
		require.Same(t, second, listeners[0])
		require.Empty(t, manager.inflight)
	})
}

// TestFetchTxsRequeuesListenersWhenLookupFails verifies that a listener whose
// ledger lookup fails stays registered and fires on the next block that
// carries its event.
func TestFetchTxsRequeuesListenersWhenLookupFails(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		manager, callback := newDeliveredListenerManager(t)
		listener := newTestListener("listener-1")
		evicted := map[EventID][]ListenerEntry[testEvent]{"tx1": {listener}}

		manager.fetchTxs(testBlockNumber, evicted, &staticQueryService{err: errors.New("ledger unavailable")})
		synctest.Wait()

		manager.mu.RLock()
		_, ok := manager.listeners.Get("tx1")
		manager.mu.RUnlock()
		require.True(t, ok)

		_, err := callback(t.Context(), newBlock(1, "tx1"))
		require.NoError(t, err)
		require.Equal(t, "tx1", (<-listener.calls).ID())
	})
}

// testEvent is a minimal EventInfo implementation used in tests.
type testEvent struct {
	id     string
	status string
}

// ID implements EventInfo and returns the unique identifier for the event.
func (e testEvent) ID() EventID {
	return e.id
}

// testListener is a ListenerEntry stub that records every OnStatus invocation
// in a buffered channel so tests can assert on the received events.
type testListener struct {
	id    string
	calls chan testEvent
}

// newTestListener creates a testListener with the given id and a pre-allocated
// calls channel sized to testListenerBufferSize.
func newTestListener(id string) *testListener {
	return &testListener{
		id:    id,
		calls: make(chan testEvent, testListenerBufferSize),
	}
}

// Namespace implements ListenerEntry and returns an empty namespace, meaning
// the listener applies to all namespaces.
func (*testListener) Namespace() vstore.Namespace {
	return ""
}

// OnStatus implements ListenerEntry and forwards the received event to the
// calls channel so the test can observe it.
func (l *testListener) OnStatus(_ context.Context, info testEvent) {
	l.calls <- info
}

// Equals implements ListenerEntry and reports whether other is a *testListener
// with the same id.
func (l *testListener) Equals(other ListenerEntry[testEvent]) bool {
	otherListener, ok := other.(*testListener)
	return ok && otherListener.id == l.id
}

// staticMapper is an EventInfoMapper stub that returns a fixed set of events
// per transaction index. If err is non-nil, MapTxData returns that error
// instead.
type staticMapper struct {
	eventsByTx []map[vstore.Namespace]testEvent
	err        error
}

// MapTxData returns the pre-configured namespace→event map for the given txNum,
// or err if it is set.
func (m staticMapper) MapTxData(_ context.Context, _ []byte, _ *cb.BlockMetadata, _ driver.BlockNum, txNum driver.TxNum) (map[vstore.Namespace]testEvent, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.eventsByTx[int(txNum)], nil
}

// MapProcessedTx satisfies the EventInfoMapper interface and always returns nil.
func (staticMapper) MapProcessedTx(_ *fabric.ProcessedTransaction) ([]testEvent, error) {
	return nil, nil
}

// staticQueryService is a QueryByIDService stub that streams a fixed slice of
// events on each QueryByID call and records the parameters it received.
type staticQueryService struct {
	events         []testEvent
	err            error
	startingBlock  driver.BlockNum
	evictedLookups map[EventID][]ListenerEntry[testEvent]
}

// QueryByID returns a buffered channel pre-loaded with the configured events.
// It records startingBlock and evicted for post-call assertions. If err is set,
// QueryByID returns that error instead.
func (s *staticQueryService) QueryByID(_ context.Context, startingBlock driver.BlockNum, evicted map[EventID][]ListenerEntry[testEvent]) (<-chan []testEvent, error) {
	if s.err != nil {
		return nil, s.err
	}

	s.startingBlock = startingBlock
	s.evictedLookups = evicted
	ch := make(chan []testEvent, 1)
	ch <- s.events
	close(ch)
	return ch, nil
}

// blockingQueryService is a QueryByIDService stub that, once release is
// closed, sends events and closes its channel.
type blockingQueryService struct {
	release chan struct{}
	events  []testEvent
}

func (s *blockingQueryService) QueryByID(_ context.Context, _ driver.BlockNum, _ map[EventID][]ListenerEntry[testEvent]) (<-chan []testEvent, error) {
	ch := make(chan []testEvent, 1)
	go func() {
		<-s.release
		if len(s.events) > 0 {
			ch <- s.events
		}
		close(ch)
	}()
	return ch, nil
}

// rejectedTx is the transaction payload txIDMapper fails to map.
const rejectedTx = "rejected"

// txIDMapper is an EventInfoMapper stub that maps each transaction to the event
// whose ID is the transaction payload, and rejects rejectedTx.
type txIDMapper struct{}

func (txIDMapper) MapTxData(_ context.Context, tx []byte, _ *cb.BlockMetadata, _ driver.BlockNum, _ driver.TxNum) (map[vstore.Namespace]testEvent, error) {
	if string(tx) == rejectedTx {
		return nil, errors.New("malformed transaction")
	}
	return map[vstore.Namespace]testEvent{"ns": {id: string(tx)}}, nil
}

func (txIDMapper) MapProcessedTx(_ *fabric.ProcessedTransaction) ([]testEvent, error) {
	return nil, nil
}

// newBlock returns block number num carrying the transaction payloads txs.
func newBlock(num driver.BlockNum, txs ...string) *cb.Block {
	data := make([][]byte, len(txs))
	for i, tx := range txs {
		data[i] = []byte(tx)
	}
	return &cb.Block{
		Header:   &cb.BlockHeader{Number: num},
		Data:     &cb.BlockData{Data: data},
		Metadata: &cb.BlockMetadata{},
	}
}

// newDeliveredListenerManager starts a sequential ListenerManager with a
// txIDMapper on a recordingDelivery and returns it with the block callback it
// passed to the delivery.
func newDeliveredListenerManager(t *testing.T) (*ListenerManager[testEvent], driver.BlockCallback) {
	t.Helper()

	delivery := &recordingDelivery{called: make(chan driver.BlockCallback, 1)}
	manager, err := NewListenerManager[testEvent](
		t.Context(),
		testLogger(t),
		ListenerManagerConfig{Sequential: true},
		delivery,
		&staticQueryService{},
		nil,
		txIDMapper{},
	)
	require.NoError(t, err)
	return manager, waitForCallback(t, delivery.called)
}

// recordingDelivery is a Delivery stub that captures the BlockCallback passed
// to ScanBlock so tests can inspect it after construction.
type recordingDelivery struct {
	called chan driver.BlockCallback
}

// ScanBlock implements Delivery by forwarding callback to the called channel
// and returning nil, simulating a delivery service that starts successfully.
func (d *recordingDelivery) ScanBlock(_ context.Context, callback driver.BlockCallback) error {
	d.called <- callback
	return nil
}

// newTestListenerManager creates a ListenerManager wired with in-memory caches
// and a no-op staticMapper for use in unit tests. It runs in sequential mode
// so block callbacks are deterministic and do not require synchronisation.
func newTestListenerManager(t *testing.T) *ListenerManager[testEvent] {
	t.Helper()

	logger := testLogger(t)
	return &ListenerManager[testEvent]{
		ctx:                context.Background(),
		logger:             logger,
		mapper:             &parallelBlockMapper[testEvent]{logger: logger, cap: 1, mapper: staticMapper{}},
		listeners:          cache.NewMapCache[EventID, []ListenerEntry[testEvent]](),
		permanentListeners: map[EventID][]ListenerEntry[testEvent]{},
		inflight:           map[EventID][]inflightEntry[testEvent]{},
		events:             cache.NewMapCache[EventID, testEvent](),
		sequential:         true,
	}
}

// testLogger returns a named Logger suitable for use inside a test. The helper
// flag ensures that failure messages point to the calling test function rather
// than to this helper.
func testLogger(t *testing.T) logging.Logger {
	t.Helper()

	return logging.MustGetLogger("events", "test")
}

// waitForEvent blocks until an event is received on ch or the test-scoped
// timeout elapses, in which case the test is marked as failed immediately.
func waitForEvent(t *testing.T, ch <-chan testEvent) testEvent {
	t.Helper()

	select {
	case event := <-ch:
		return event
	case <-time.After(testListenerTimeout):
		t.Fatal("timed out waiting for listener callback")
		return testEvent{}
	}
}

// waitForCallback blocks until a BlockCallback is received on ch or the
// test-scoped timeout elapses, in which case the test is marked as failed.
func waitForCallback(t *testing.T, ch <-chan driver.BlockCallback) driver.BlockCallback {
	t.Helper()

	select {
	case callback := <-ch:
		return callback
	case <-time.After(testListenerTimeout):
		t.Fatal("timed out waiting for delivery callback")
		return nil
	}
}
