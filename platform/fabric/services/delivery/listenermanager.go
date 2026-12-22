/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package delivery provides listener managers that scan the blocks a channel's delivery
// service streams and notify the listeners registered for a transaction ID.
package delivery

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	"github.com/hyperledger-labs/fabric-smart-client/internal/cache"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// EventID identifies the event listeners register for, a transaction ID.
type EventID = string

// EventInfo is an event a [ListenerManager] delivers to the listeners of its ID.
type EventInfo interface {
	// ID returns the ID listeners register for to receive this event.
	ID() EventID
}

// EventInfoMapper maps the transactions of a block to the events a
// ListenerManager delivers to listeners.
type EventInfoMapper[T EventInfo] interface {
	// MapTxData maps the envelope tx at position txNum of block blockNum. It is
	// not called for an invalid envelope shadowed by a valid one with the same
	// txID in the block, so a forged envelope cannot reach listeners ahead of the
	// honest one. If it returns an error, the manager logs it and skips the
	// transaction; the other transactions of the block still reach their
	// listeners.
	MapTxData(ctx context.Context, tx []byte, block *cb.BlockMetadata, blockNum driver.BlockNum, txNum driver.TxNum) (map[vstore.Namespace]T, error)
	// MapProcessedTx maps tx, a transaction fetched from the ledger, to its
	// events.
	MapProcessedTx(tx *fabric.ProcessedTransaction) ([]T, error)
}

// ListenerEntry is a listener registered with a [ListenerManager] for an event ID.
type ListenerEntry[T EventInfo] interface {
	// Namespace returns the namespace this entry refers to. It can be empty.
	Namespace() vstore.Namespace
	// OnStatus is the callback for the transaction
	OnStatus(ctx context.Context, info T)
	// Equals compares a listener entry for the deletion
	Equals(other ListenerEntry[T]) bool
}

// QueryByIDService looks up on the ledger the events whose listeners timed out
// in a [ListenerManager].
//
// The manager registers the listeners of every ID the lookup sends no event for
// again, whatever the reason: the next block notifies them, or the next timeout
// looks them up again, so the same IDs may be looked up more than once. An
// implementation looks only at what is on the ledger and does not wait for
// later blocks. It sends an event for every ID it can resolve, including a final
// one for an ID that can never be delivered: an ID it leaves out is looked up
// again at every timeout until its listeners are removed.
type QueryByIDService[T EventInfo] interface {
	// QueryByID looks up the events of the IDs in evicted, sends them on the
	// returned channel in batches and closes it. The manager notifies every
	// listener of an ID in evicted of each event with that ID; an ID counts as
	// found once any of its events arrives. If QueryByID returns an error, the
	// manager registers every listener of evicted again. A listener removed
	// during the lookup is not registered again. QueryByID must not modify
	// evicted. startingBlock is the last block the manager has processed; the
	// events may be in earlier blocks.
	QueryByID(ctx context.Context, startingBlock driver.BlockNum, evicted map[EventID][]ListenerEntry[T]) (<-chan []T, error)
}

// Delivery is the block source of a [ListenerManager].
type Delivery interface {
	// ScanBlock invokes callback on each block, as [driver.Delivery.ScanBlock]
	// does, until callback returns true or an error, or ctx ends. The
	// manager calls it only once, so it reconnects after connection failures
	// itself.
	ScanBlock(ctx context.Context, callback driver.BlockCallback) error
}

// ListenerManagerConfig configures a ListenerManager. Its zero value processes one block
// at a time, runs each block's listeners concurrently and keeps every event.
type ListenerManagerConfig struct {
	// MapperParallelism is how many transactions of a block are mapped to
	// events at once; 0 or 1 maps them one at a time.
	MapperParallelism int
	// BlockProcessParallelism is how many blocks are processed at once; 0 or 1
	// processes them one at a time.
	BlockProcessParallelism int
	// ListenerTimeout is about how long the listeners of an ID wait before the
	// manager looks the ID up on the ledger, counted from the first listener
	// registered for it. The manager checks once per ListenerTimeout, so the
	// lookup can come up to twice that late; 0 lets them wait until removed.
	ListenerTimeout time.Duration
	// LRUSize is how many recent events the cache keeps when it drops the
	// oldest. If LRUSize or LRUBuffer is not positive, the cache is unbounded.
	LRUSize int
	// LRUBuffer is how many events beyond LRUSize the cache holds: once it
	// holds more than LRUSize+LRUBuffer events, it drops the oldest until
	// LRUSize remain.
	LRUBuffer int
	// Sequential runs the listeners of a block one after the other, on the
	// goroutine that processes the block, so a slow listener delays the blocks
	// after it. Blocks are in order only if BlockProcessParallelism is 0 or 1.
	// A listener added for an event the cache already holds still runs on its
	// own goroutine.
	Sequential bool
}

// ListenerManager scans the blocks of a [Delivery], maps their transactions to
// events with an [EventInfoMapper], and notifies the listeners registered for
// each event's ID. It keeps recent events, so a listener added after its event
// is notified right away.
type ListenerManager[T EventInfo] struct {
	ctx    context.Context
	logger logging.Logger
	tracer trace.Tracer
	mapper *parallelBlockMapper[T]

	lastBlockNum               atomic.Uint64
	mu                         sync.RWMutex
	listeners                  cache.Map[EventID, []ListenerEntry[T]]
	permanentListeners         map[EventID][]ListenerEntry[T]
	events                     cache.Map[EventID, T]
	delivery                   Delivery
	blockProcessingParallelism int
	sequential                 bool
	// inflight holds the listeners handed to a ledger lookup, guarded by
	// inflightMu. The timeout cache adds to it under its own lock, so code
	// holding inflightMu never takes mu or that lock.
	inflightMu sync.Mutex
	inflight   map[EventID][]inflightEntry[T]
}

// inflightEntry is a listener handed to the ledger lookup identified by lookup.
type inflightEntry[T EventInfo] struct {
	lookup   *byte
	listener ListenerEntry[T]
}

// NewListenerManager returns a [ListenerManager] configured by config and starts
// scanning delivery on a new goroutine, until ctx ends. If config sets a
// ListenerTimeout, the listeners that time out are passed to queryService.
func NewListenerManager[T EventInfo](
	ctx context.Context,
	logger logging.Logger,
	config ListenerManagerConfig,
	delivery Delivery,
	queryService QueryByIDService[T],
	tracer trace.Tracer,
	mapper EventInfoMapper[T],
) (*ListenerManager[T], error) {
	var events cache.Map[EventID, T]
	if config.LRUSize > 0 && config.LRUBuffer > 0 {
		events = cache.NewFIFOCache(config.LRUSize, config.LRUBuffer, func(evicted map[EventID]T) {
			logger.Debugf("evicted keys [%s]. If they are looked up, they will be fetched directly from the ledger from now on...", logging.Keys(evicted))
		})
	} else {
		events = cache.NewMapCache[EventID, T]()
	}
	flm := &ListenerManager[T]{
		ctx:                        ctx,
		logger:                     logger,
		mapper:                     &parallelBlockMapper[T]{logger: logger, cap: max(config.MapperParallelism, 1), mapper: mapper},
		tracer:                     tracer,
		events:                     events,
		blockProcessingParallelism: config.BlockProcessParallelism,
		delivery:                   delivery,
		permanentListeners:         make(map[EventID][]ListenerEntry[T]),
		inflight:                   make(map[EventID][]inflightEntry[T]),
		sequential:                 config.Sequential,
	}
	var listeners cache.Map[EventID, []ListenerEntry[T]]
	if config.ListenerTimeout > 0 {
		listeners = cache.NewTimeoutCache(ctx, config.ListenerTimeout, func(evicted map[EventID][]ListenerEntry[T]) {
			if len(evicted) == 0 {
				return
			}
			lastBlockNum := flm.lastBlockNum.Load()
			logger.Warnf(
				"listeners for TXs [%s] timed out. Last Block Num [%d]. Either the TX finality is too slow or it reached finality too long ago and were evicted from the events cache. The IDs will be queried directly from ledger (when the batch is cut)...",
				logging.Keys(evicted),
				lastBlockNum,
			)
			flm.fetchTxs(lastBlockNum, evicted, queryService)
		})
	} else {
		listeners = cache.NewMapCache[EventID, []ListenerEntry[T]]()
	}
	flm.listeners = listeners

	logger.Debugf("starting delivery service...")
	go flm.start()

	return flm, nil
}

func (m *ListenerManager[T]) start() {
	// In case the delivery service fails, it will try to reconnect automatically.
	err := m.delivery.ScanBlock(m.ctx, m.newBlockCallback())
	m.logger.Errorf("failed running delivery: %v", err)
}

func (m *ListenerManager[T]) newBlockCallback() driver.BlockCallback {
	// The callback never stops delivery: a transaction the mapper rejects is
	// skipped, so every later block still reaches the listeners.
	if m.blockProcessingParallelism <= 1 {
		return func(ctx context.Context, block *cb.Block) (bool, error) {
			m.onBlock(ctx, block)
			return false, nil
		}
	}
	eg := errgroup.Group{}
	eg.SetLimit(m.blockProcessingParallelism)
	return func(ctx context.Context, block *cb.Block) (bool, error) {
		eg.Go(func() error {
			m.onBlock(ctx, block)
			return nil
		})
		return false, nil
	}
}

func (m *ListenerManager[T]) onBlock(ctx context.Context, block *cb.Block) {
	m.logger.Debugf("new block with %d buckets detected [%d]", len(block.Data.Data), block.Header.Number)

	buckets := m.mapper.Map(ctx, block)

	invokedEventIDs := make([]EventID, 0)

	m.mu.Lock()
	defer m.mu.Unlock()

	m.lastBlockNum.Store(block.Header.Number)

	for _, events := range buckets {
		for ns, event := range events {
			m.logger.Debugf("look for listeners of [%s:%s]", ns, event.ID())
			// We expect there to be only one namespace.
			// The complexity is better with a deliveryListenerEntry slice (because of the write operations)
			// If more namespaces are expected, it is worth switching to a map.
			listeners, ok := m.listeners.Get(event.ID())
			if ok {
				invokedEventIDs = append(invokedEventIDs, event.ID())
			}
			pListeners := m.permanentListeners[event.ID()]
			listeners = append(listeners, pListeners...)

			m.logger.Debugf(
				"invoking [%d] listeners and [%d] permanent listeners for [%s], sequentially [%v]",
				len(listeners),
				len(pListeners),
				event.ID(),
				m.sequential,
			)
			if m.sequential {
				for _, entry := range listeners {
					entry.OnStatus(ctx, event)
				}
			} else {
				// run them in parallel
				for _, entry := range listeners {
					go entry.OnStatus(ctx, event)
				}
			}
		}
	}
	m.logger.Debugf("invoked listeners for %d EventIDs: [%v]. Removing listeners...", len(invokedEventIDs), invokedEventIDs)

	for _, events := range buckets {
		for ns, event := range events {
			m.logger.Debugf("Mapping for ns [%s]", ns)
			m.events.Put(event.ID(), event)
		}
	}
	m.logger.Debugf("current size of cache: %d", m.events.Len())

	m.listeners.Delete(invokedEventIDs...)
	m.logger.Debugf("removed listeners for %d invoked EventIDs: %v", len(invokedEventIDs), invokedEventIDs)
}

// AddEventListener registers e for the event with ID id. If the manager already
// holds that event, it notifies e on a new goroutine and does not register it;
// otherwise e is notified of the events with that ID in the next block that has
// one, once per namespace the mapper returns and whatever e's namespace, and then
// removed. If the manager's configuration sets a ListenerTimeout and no event
// arrives in time, e is notified of the event its [QueryByIDService] finds
// instead, or registered again if it finds none. A caller that stops waiting
// removes e with [ListenerManager.RemoveEventListener].
func (m *ListenerManager[T]) AddEventListener(id EventID, e ListenerEntry[T]) error {
	m.mu.RLock()
	if event, ok := m.events.Get(id); ok {
		defer m.mu.RUnlock()
		m.logger.Debugf("found event [%s]. Invoking listener directly", id)
		go e.OnStatus(m.ctx, event)
		return nil
	}
	m.mu.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addEventListenerLocked(id, e)
	return nil
}

// addEventListenerLocked is AddEventListener for a caller holding mu.
func (m *ListenerManager[T]) addEventListenerLocked(id EventID, e ListenerEntry[T]) {
	m.logger.Debugf("checking if value has been added meanwhile for [%s]", id)
	if event, ok := m.events.Get(id); ok {
		m.logger.Debugf("found event [%s]! Invoking listener directly", id)
		go e.OnStatus(m.ctx, event)
		return
	}
	m.logger.Debugf("value not found. Appending listener for [%s]", id)
	m.listeners.Update(id, func(_ bool, listeners []ListenerEntry[T]) (bool, []ListenerEntry[T]) {
		return true, append(listeners, e)
	})
}

// AddPermanentEventListener registers e for every event with ID id, until
// [ListenerManager.RemoveEventListener] removes it. If the manager already holds
// that event, it also notifies e of it on a new goroutine. After a delivery
// reconnect, e can be notified of the same event twice.
func (m *ListenerManager[T]) AddPermanentEventListener(id EventID, e ListenerEntry[T]) error {
	m.mu.Lock()
	m.logger.Debugf("checking if value has been added meanwhile for [%s]", id)
	defer m.mu.Unlock()
	if event, ok := m.events.Get(id); ok {
		m.logger.Debugf("found event [%s]! Invoking listener directly", id)
		go e.OnStatus(m.ctx, event)
	}
	m.logger.Debugf("appending permanent listener for [%s]", id)
	pListeners := m.permanentListeners[id]
	pListeners = append(pListeners, e)
	m.permanentListeners[id] = pListeners
	return nil
}

// RemoveEventListener removes every listener for id that is [ListenerEntry.Equals]
// to e, whether AddEventListener or AddPermanentEventListener registered it. A
// listener removed while its ledger lookup runs is not registered again, but is
// still notified of an event that lookup finds. It returns an error if it
// removed none.
func (m *ListenerManager[T]) RemoveEventListener(id EventID, e ListenerEntry[T]) error {
	m.logger.Debugf("manually invoked listener removal for [%s]", id)
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := false
	without := func(listeners []ListenerEntry[T]) []ListenerEntry[T] {
		n := len(listeners)
		listeners = slices.DeleteFunc(listeners, e.Equals)
		removed = removed || len(listeners) < n
		return listeners
	}
	m.listeners.Update(id, func(_ bool, listeners []ListenerEntry[T]) (bool, []ListenerEntry[T]) {
		listeners = without(listeners)
		return len(listeners) > 0, listeners
	})
	if pListeners, ok := m.permanentListeners[id]; ok {
		if pListeners = without(pListeners); len(pListeners) > 0 {
			m.permanentListeners[id] = pListeners
		} else {
			delete(m.permanentListeners, id)
		}
	}
	m.inflightMu.Lock()
	if entries, ok := m.inflight[id]; ok {
		n := len(entries)
		entries = slices.DeleteFunc(entries, func(entry inflightEntry[T]) bool { return e.Equals(entry.listener) })
		removed = removed || len(entries) < n
		if len(entries) > 0 {
			m.inflight[id] = entries
		} else {
			delete(m.inflight, id)
		}
	}
	m.inflightMu.Unlock()
	if removed {
		return nil
	}
	return errors.Errorf("could not find listener [%v] in eventID [%s]", e, id)
}

// addInflight records the listeners in evicted as handed to lookup.
func (m *ListenerManager[T]) addInflight(lookup *byte, evicted map[EventID][]ListenerEntry[T]) {
	m.inflightMu.Lock()
	defer m.inflightMu.Unlock()
	for id, listeners := range evicted {
		for _, listener := range listeners {
			m.inflight[id] = append(m.inflight[id], inflightEntry[T]{lookup: lookup, listener: listener})
		}
	}
}

// requeue ends lookup, which looked up the IDs of evicted. It registers the
// listeners still in flight for lookup whose ID is not in found again, so the
// next block or the next timeout can notify them; a listener removed during the
// lookup stays removed. It holds mu throughout, so a concurrent
// RemoveEventListener finds each listener either in flight or registered again.
func (m *ListenerManager[T]) requeue(lookup *byte, evicted map[EventID][]ListenerEntry[T], found map[EventID]struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	missing := make(map[EventID][]ListenerEntry[T])
	m.inflightMu.Lock()
	for id := range evicted {
		entries := slices.DeleteFunc(m.inflight[id], func(entry inflightEntry[T]) bool {
			if entry.lookup != lookup {
				return false
			}
			if _, ok := found[id]; !ok {
				missing[id] = append(missing[id], entry.listener)
			}
			return true
		})
		if len(entries) > 0 {
			m.inflight[id] = entries
		} else {
			delete(m.inflight, id)
		}
	}
	m.inflightMu.Unlock()
	if len(missing) == 0 {
		return
	}
	m.logger.Debugf("registering the listeners of [%s] again, their lookup found no event", logging.Keys(missing))
	for id, listeners := range missing {
		for _, listener := range listeners {
			m.addEventListenerLocked(id, listener)
		}
	}
}

// fetchTxs looks up the events of evicted with queryService on a new goroutine,
// notifies their listeners, and then registers the listeners of the IDs it
// found no event for again. The timeout cache calls it under its lock, so the
// listeners are in flight before the cache releases them and
// RemoveEventListener finds each one either in the cache or in flight.
func (m *ListenerManager[T]) fetchTxs(lastBlock driver.BlockNum, evicted map[EventID][]ListenerEntry[T], queryService QueryByIDService[T]) {
	lookup := new(byte) // non-zero size, so every lookup gets a distinct pointer
	m.addInflight(lookup, evicted)
	go func() {
		ch, err := queryService.QueryByID(m.ctx, lastBlock, evicted)
		if err != nil {
			m.logger.Errorf("failed looking up timed-out listeners [%s] on the ledger, registering them again: %s", logging.Keys(evicted), err.Error())
			m.requeue(lookup, evicted, nil)
			return
		}
		found := make(map[EventID]struct{})
		// Listener notifications carry no error to propagate, so a plain WaitGroup is
		// enough; it exists only so this goroutine outlives the notifications it fans
		// out, rather than leaving them unowned.
		var wg sync.WaitGroup
		for events := range ch {
			m.logger.DebugfContext(m.ctx, "received [%d] events", len(events))
			for _, event := range events {
				found[event.ID()] = struct{}{}
				m.logger.DebugfContext(m.ctx, "evicted event [%s], notify [%d] listeners", event.ID(), len(evicted[event.ID()]))

				for i, listener := range evicted[event.ID()] {
					m.logger.DebugfContext(m.ctx, "calling listener [%d], event [%s]", i, event.ID())
					if m.sequential {
						listener.OnStatus(m.ctx, event)
					} else {
						wg.Go(func() { listener.OnStatus(m.ctx, event) })
					}
				}
			}
		}
		m.requeue(lookup, evicted, found)
		wg.Wait()
	}()
}

type parallelBlockMapper[T EventInfo] struct {
	logger logging.Logger
	mapper EventInfoMapper[T]
	cap    int
}

// Map maps the transactions of block to their events, one map per transaction.
// A transaction the mapper rejects is logged and left nil.
func (m *parallelBlockMapper[T]) Map(ctx context.Context, block *cb.Block) []map[vstore.Namespace]T {
	m.logger.Debugf("mapping block [%d]", block.Header.Number)
	eg := errgroup.Group{}
	eg.SetLimit(m.cap)
	results := make([]map[vstore.Namespace]T, len(block.Data.Data))
	shadowed := committer.ShadowedEnvelopes(block, committer.IsFabricValid)
	for i, tx := range block.Data.Data {
		if shadowed != nil && shadowed[i] {
			continue
		}
		eg.Go(func() error {
			event, err := m.mapper.MapTxData(ctx, tx, block.Metadata, block.Header.Number, driver.TxNum(i))
			if err != nil {
				m.logger.Warnf("skipping tx [%d] of block [%d], failed mapping it: %v", i, block.Header.Number, err)
				return nil
			}
			results[i] = event
			return nil
		})
	}
	_ = eg.Wait()
	return results
}
