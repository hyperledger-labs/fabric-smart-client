/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package delivery provides listener managers that scan the blocks a channel's delivery
// service streams and notify the listeners registered for a transaction ID.
package delivery

import (
	"context"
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

type EventID = string

type EventInfo interface {
	ID() EventID
}

// EventInfoMapper maps the transactions of a block to the events a
// ListenerManager delivers to listeners.
type EventInfoMapper[T EventInfo] interface {
	// MapTxData maps the envelope tx at position txNum of block blockNum. It is
	// not called for an invalid envelope shadowed by a valid one with the same
	// txID in the block, so a forged envelope cannot reach listeners ahead of the
	// honest one.
	MapTxData(ctx context.Context, tx []byte, block *cb.BlockMetadata, blockNum driver.BlockNum, txNum driver.TxNum) (map[vstore.Namespace]T, error)
	MapProcessedTx(tx *fabric.ProcessedTransaction) ([]T, error)
}

type ListenerEntry[T EventInfo] interface {
	// Namespace returns the namespace this entry refers to. It can be empty.
	Namespace() vstore.Namespace
	// OnStatus is the callback for the transaction
	OnStatus(ctx context.Context, info T)
	// Equals compares a listener entry for the deletion
	Equals(other ListenerEntry[T]) bool
}

type QueryByIDService[T EventInfo] interface {
	QueryByID(ctx context.Context, startingBlock driver.BlockNum, evicted map[EventID][]ListenerEntry[T]) (<-chan []T, error)
}

type Delivery interface {
	ScanBlock(background context.Context, callback driver.BlockCallback) error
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
	// ListenerTimeout is how long a listener waits before the manager looks
	// its transaction up on the ledger; 0 lets it wait until it is removed.
	ListenerTimeout time.Duration
	// LRUSize and LRUBuffer bound the cache of recent events: once it holds
	// more than LRUSize+LRUBuffer events, it drops the oldest until LRUSize
	// remain. If either is 0, the cache is unbounded.
	LRUSize   int
	LRUBuffer int
	// Sequential runs the listeners of a block one after the other, on the
	// goroutine that processes the block, so a slow listener delays the blocks
	// after it. Blocks are in order only if BlockProcessParallelism is 0 or 1.
	// A listener added for an event the cache already holds still runs on its
	// own goroutine.
	Sequential bool
}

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
	ignoreBlockErrors          bool
	sequential                 bool
}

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
		ignoreBlockErrors:          true,
		blockProcessingParallelism: config.BlockProcessParallelism,
		delivery:                   delivery,
		permanentListeners:         make(map[EventID][]ListenerEntry[T]),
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
			fetchTxs(flm.ctx, logger, lastBlockNum, evicted, queryService, config.Sequential)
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
	if m.blockProcessingParallelism <= 1 {
		return func(ctx context.Context, block *cb.Block) (bool, error) {
			err := m.onBlock(ctx, block)
			return !m.ignoreBlockErrors && err != nil, err
		}
	}
	eg := errgroup.Group{}
	eg.SetLimit(m.blockProcessingParallelism)
	return func(ctx context.Context, block *cb.Block) (bool, error) {
		eg.Go(func() error {
			if err := m.onBlock(ctx, block); err != nil {
				m.logger.Warnf("Mapping block [%d] errored: %v", block.Header.Number, err)
			}
			return nil
		})
		return false, nil
	}
}

func (m *ListenerManager[T]) onBlock(ctx context.Context, block *cb.Block) error {
	m.logger.Debugf("new block with %d buckets detected [%d]", len(block.Data.Data), block.Header.Number)

	buckets, err := m.mapper.Map(ctx, block)
	if err != nil {
		return errors.Wrapf(err, "failed to process block [%d]", block.Header.Number)
	}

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

	return nil
}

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
	m.logger.Debugf("checking if value has been added meanwhile for [%s]", id)
	defer m.mu.Unlock()
	if event, ok := m.events.Get(id); ok {
		m.logger.Debugf("found event [%s]! Invoking listener directly", id)
		go e.OnStatus(m.ctx, event)
		return nil
	}
	m.logger.Debugf("value not found. Appending listener for [%s]", id)
	m.listeners.Update(id, func(_ bool, listeners []ListenerEntry[T]) (bool, []ListenerEntry[T]) {
		return true, append(listeners, e)
	})
	return nil
}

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

func (m *ListenerManager[T]) RemoveEventListener(id EventID, e ListenerEntry[T]) error {
	m.logger.Debugf("manually invoked listener removal for [%s]", id)
	m.mu.Lock()
	defer m.mu.Unlock()
	ok := m.listeners.Update(id, func(_ bool, listeners []ListenerEntry[T]) (bool, []ListenerEntry[T]) {
		for i, entry := range listeners {
			if entry.Equals(e) {
				listeners = append(listeners[:i], listeners[i+1:]...)
			}
		}
		return len(listeners) > 0, listeners
	})
	if ok {
		return nil
	}
	return errors.Errorf("could not find listener [%v] in eventID [%s]", e, id)
}

func fetchTxs[T EventInfo](
	ctx context.Context,
	logger logging.Logger,
	lastBlock driver.BlockNum,
	evicted map[EventID][]ListenerEntry[T],
	queryService QueryByIDService[T],
	sequential bool,
) {
	go func() {
		ch, err := queryService.QueryByID(ctx, lastBlock, evicted)
		if err != nil {
			logger.Errorf("failed scanning: %s", err.Error())
			return
		}
		// Listener notifications carry no error to propagate, so a plain WaitGroup is
		// enough; it exists only so this goroutine outlives the notifications it fans
		// out, rather than leaving them unowned.
		var wg sync.WaitGroup
		for events := range ch {
			logger.DebugfContext(ctx, "received [%d] events", len(events))
			for _, event := range events {
				logger.DebugfContext(ctx, "evicted event [%s], notify [%d] listeners", event.ID(), len(evicted[event.ID()]))

				for i, listener := range evicted[event.ID()] {
					logger.DebugfContext(ctx, "calling listener [%d], event [%s]", i, event.ID())
					if sequential {
						listener.OnStatus(ctx, event)
					} else {
						wg.Go(func() { listener.OnStatus(ctx, event) })
					}
				}
			}
		}
		wg.Wait()
	}()
}

type parallelBlockMapper[T EventInfo] struct {
	logger logging.Logger
	mapper EventInfoMapper[T]
	cap    int
}

func (m *parallelBlockMapper[T]) Map(ctx context.Context, block *cb.Block) ([]map[vstore.Namespace]T, error) {
	m.logger.Debugf("mapping block [%d]", block.Header.Number)
	eg := errgroup.Group{}
	eg.SetLimit(m.cap)
	results := make([]map[vstore.Namespace]T, len(block.Data.Data))
	shadowed := committer.ShadowedEnvelopes(block)
	for i, tx := range block.Data.Data {
		if shadowed != nil && shadowed[i] {
			continue
		}
		eg.Go(func() error {
			event, err := m.mapper.MapTxData(ctx, tx, block.Metadata, block.Header.Number, driver.TxNum(i))
			if err != nil {
				return err
			}
			results[i] = event
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}
	return results, nil
}
