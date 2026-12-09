/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package cache_test

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/cache"
)

const (
	evictionTimeout = 10 * time.Millisecond
	timeout         = 10 * evictionTimeout
	tick            = evictionTimeout / 4
)

func TestTimeoutSimple(t *testing.T) {
	t.Parallel()
	var mu sync.RWMutex
	allEvicted := make(map[int]string)

	input := map[int]string{1: "a", 2: "b", 3: "c", 4: "d", 5: "e"}

	c := cache.NewTimeoutCache(t.Context(), evictionTimeout, func(evicted map[int]string) {
		mu.Lock()
		maps.Copy(allEvicted, evicted)
		mu.Unlock()
	})

	for k, v := range input {
		c.Put(k, v)
	}

	// An eviction may run between the Puts and this check, so every item is either still
	// cached or already evicted, with its value. The cache calls onEvict under its own lock,
	// so an item Get no longer finds has reached allEvicted; mu is not held across Get, or
	// that onEvict would wait for it while Get waits for the cache.
	var missing []int
	for k, expected := range input {
		actual, ok := c.Get(k)
		if !ok {
			missing = append(missing, k)
			continue
		}
		require.Equal(t, expected, actual)
	}
	mu.RLock()
	for _, k := range missing {
		require.Equal(t, input[k], allEvicted[k], "item %d is neither cached nor evicted", k)
	}
	for k, v := range allEvicted {
		require.Equal(t, input[k], v)
	}
	mu.RUnlock()

	require.EventuallyWithT(t, func(a *assert.CollectT) {
		// eventually our cache is empty again due to eviction
		assert.Equal(a, 0, c.Len())
	}, timeout, tick)

	mu.RLock()
	require.Equal(t, input, allEvicted)
	mu.RUnlock()

	_, ok := c.Get(1)
	require.False(t, ok)
}

func TestTimeoutParallel(t *testing.T) {
	t.Parallel()
	numItem := 100

	var evictedCount atomic.Int32
	c := cache.NewTimeoutCache(t.Context(), evictionTimeout, func(evicted map[int]string) { evictedCount.Add(int32(len(evicted))) })

	var wg sync.WaitGroup
	wg.Add(numItem)
	for i := range numItem {
		go func(i int) {
			c.Put(i, fmt.Sprintf("item-%d", i))
			wg.Done()
		}(i)
	}
	wg.Wait()

	// CPU contention may cause items to be evicted during insertion.
	// Verify ranges instead of exact values to avoid flakiness.
	initialLen := c.Len()
	initialEvicted := int(evictedCount.Load())

	require.GreaterOrEqual(t, initialLen, 0)
	require.LessOrEqual(t, initialLen, numItem)
	require.GreaterOrEqual(t, initialEvicted, 0)
	require.LessOrEqual(t, initialEvicted, numItem)

	require.EventuallyWithT(t, func(a *assert.CollectT) {
		// eventually our cache is empty again due to eviction
		assert.Equal(a, 0, c.Len())
	}, timeout, tick)

	// once empty evictedCount should match the number of items we cached before
	require.Equal(t, numItem, int(evictedCount.Load()))
}

// TestTimeoutCache_CleanupGoroutineStopsOnCancel asserts the background eviction
// goroutine is bound to the context handed to the constructor. The caches below tick
// once an hour, so nothing but the cancel can retire them; goleak fails the test if
// any of them survives it.
func TestTimeoutCache_CleanupGoroutineStopsOnCancel(t *testing.T) { //nolint:paralleltest // uses goleak.VerifyNone; must run serially
	defer goleak.VerifyNone(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	for range 50 {
		c := cache.NewTimeoutCache[int, int](ctx, time.Hour, func(map[int]int) {})
		c.Put(1, 1)
	}

	cancel()
}

// TestTimeoutCache_NonPositiveTimeout asserts a misconfigured (non-positive) eviction
// timeout disables eviction instead of panicking. time.NewTicker panics on d <= 0, and
// it would do so inside the cleanup goroutine, taking the whole process down.
//
// The caches are built on a context that is never cancelled, so goleak doubles as the
// assertion that no cleanup goroutine was started at all: had one been, it could never
// exit and would be reported as a leak.
func TestTimeoutCache_NonPositiveTimeout(t *testing.T) { //nolint:paralleltest // uses goleak.VerifyNone; must run serially
	defer goleak.VerifyNone(t)

	for _, timeout := range []time.Duration{0, -time.Second} {
		require.NotPanics(t, func() {
			c := cache.NewTimeoutCache[int, int](t.Context(), timeout, func(map[int]int) {})
			c.Put(1, 1)
			v, ok := c.Get(1)
			require.True(t, ok)
			require.Equal(t, 1, v)
		}, "a non-positive eviction timeout must not panic")
	}
}
