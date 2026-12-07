/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestIdentityCache(t *testing.T) {
	t.Parallel()

	var counter atomic.Int32
	c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
		counter.Add(1)
		return []byte("hello world"), []byte("audit"), nil
	}, 100, nil)
	defer c.Close()

	// fetch from cache (100 generated + 1 that cannot enter the queue) + 2 for the subsequent calls
	id, audit, err := c.Identity(t.Context())
	require.NoError(t, err)
	require.Equal(t, view.Identity([]byte("hello world")), id)
	require.Equal(t, []byte("audit"), audit)

	// fetch from cache
	id, audit, err = c.Identity(t.Context())
	require.NoError(t, err)
	require.Equal(t, view.Identity([]byte("hello world")), id)
	require.Equal(t, []byte("audit"), audit)

	require.Eventually(t, func() bool {
		return counter.Load() >= int32(103)
	}, 5*time.Second, 10*time.Millisecond, "expected at least 103 identities to be generated")
}

// Close stops provisioning: identities already cached are still served, nothing new is
// cached or fetched in the background, and once the cache is empty Identity falls back to
// the backend. The test runs in a synctest bubble, so synctest.Wait settles the provisioning
// goroutine instead of polling for it, and the cache timeout passes on the bubble's clock.
func TestIdentityCacheClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var counter atomic.Int32
		c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
			counter.Add(1)
			return []byte("hello world"), []byte("audit"), nil
		}, 10, nil)

		// Trigger cache initialization
		id, audit, err := c.Identity(t.Context())
		require.NoError(t, err)
		require.Equal(t, view.Identity([]byte("hello world")), id)
		require.Equal(t, []byte("audit"), audit)

		// The provisioning goroutine fills the cache and blocks on the full channel.
		synctest.Wait()
		require.Equal(t, 10, c.CacheSize(), "cache should fill up to capacity")

		// Close returns once the goroutine has stopped, so the size and the backend count
		// read after it no longer change.
		c.Close()
		initialCacheSize := c.CacheSize()
		initialCounter := counter.Load()

		// Exhaust all cached identities
		for range initialCacheSize {
			id, audit, err = c.Identity(t.Context())
			require.NoError(t, err)
			require.Equal(t, view.Identity([]byte("hello world")), id)
			require.Equal(t, []byte("audit"), audit)
		}
		require.Equal(t, 0, c.CacheSize(), "cache should be empty after exhausting all identities")

		// A provisioning goroutine still running would refill the cache before Wait returns.
		synctest.Wait()
		require.Equal(t, 0, c.CacheSize(), "cache should remain empty after close")
		require.Equal(t, initialCounter, counter.Load(), "no new identities should be generated after close")

		// With the cache empty, Identity waits out the cache timeout and asks the backend.
		id, audit, err = c.Identity(t.Context())
		require.NoError(t, err)
		require.Equal(t, view.Identity([]byte("hello world")), id)
		require.Equal(t, []byte("audit"), audit)
		require.Equal(t, initialCounter+1, counter.Load(), "identity should come from backend after cache exhausted")
		require.Equal(t, 0, c.CacheSize(), "cache should remain empty after fetching from backend")
	})
}

// A zero-sized cache has nothing provisioning it, so Identity must go straight to the
// backend instead of waiting out the cache timeout on every call.
func TestIdentityCacheDisabled(t *testing.T) {
	t.Parallel()
	var counter atomic.Int32
	c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
		counter.Add(1)
		return []byte("hello world"), []byte("audit"), nil
	}, 0, &IdentityCacheOptions{CacheTimeout: time.Minute})
	defer c.Close()

	start := time.Now()
	id, audit, err := c.Identity(t.Context())
	require.NoError(t, err)
	require.Less(t, time.Since(start), 10*time.Second)
	require.Equal(t, view.Identity([]byte("hello world")), id)
	require.Equal(t, []byte("audit"), audit)
	require.Equal(t, int32(1), counter.Load())
}

// Close must not return while the provisioning goroutine can still cache an identity. The
// goroutine is held in a backend call while Close runs. In a synctest bubble synctest.Wait
// returns once it is blocked there and Close is blocked waiting for it, so the test checks
// that Close has not returned; a Close that does not wait has returned by then. The held call
// is then released with the cache drained, and nothing may reach the cache or the backend
// after Close returns.
func TestIdentityCacheCloseWaitsForProvisioning(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		held := make(chan struct{})
		release := make(chan struct{})
		// Releases the held call if the test fails before it does, so the bubble can end.
		t.Cleanup(func() {
			select {
			case <-release:
			default:
				close(release)
			}
		})
		c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
			// The first call fills the one-slot cache; the second is held.
			calls++
			if calls == 2 {
				close(held)
				<-release
			}
			return []byte("hello world"), []byte("audit"), nil
		}, 1, &IdentityCacheOptions{CacheTimeout: time.Minute})

		// Starts provisioning and takes the cached identity, freeing the slot.
		_, _, err := c.Identity(t.Context())
		require.NoError(t, err)
		<-held

		closed := make(chan struct{})
		go func() {
			c.Close()
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Fatal("Close returned while the provisioning goroutine was still in the backend")
		default:
		}

		// Drain what the goroutine cached before it was held, then let the held call finish.
		for c.CacheSize() > 0 {
			_, _, err := c.Identity(t.Context())
			require.NoError(t, err)
		}
		close(release)
		<-closed

		// The held call's identity may have been cached before Close returned: its send and
		// the cancellation are both ready once it is released. Nothing changes afterwards.
		size, n := c.CacheSize(), calls
		synctest.Wait()
		require.Equal(t, size, c.CacheSize(), "nothing is cached after Close returns")
		require.Equal(t, n, calls, "no backend call starts after Close returns")
	})
}

// Close is safe before any Identity call, more than once, and concurrently with Identity.
func TestIdentityCacheCloseIdempotent(t *testing.T) {
	t.Parallel()

	never := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
		return []byte("id"), nil, nil
	}, 1, nil)
	never.Close()
	never.Close()

	c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
		return []byte("id"), nil, nil
	}, 1, &IdentityCacheOptions{CacheTimeout: time.Millisecond})
	// The goroutines send their errors back, so require runs on the test's own goroutine.
	const n = 4
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, _, err := c.Identity(t.Context())
			errs <- err
		})
		wg.Go(c.Close)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	c.Close()
}

// Every request to a zero-sized cache goes to the backend directly, so its error reaches the
// caller.
func TestIdentityCacheBackendError(t *testing.T) {
	t.Parallel()
	backendErr := errors.New("backend failure")
	backend := func(context.Context) (view.Identity, []byte, error) {
		return nil, nil, backendErr
	}

	disabled := NewIdentityCache(backend, 0, nil)
	defer disabled.Close()
	_, _, err := disabled.Identity(t.Context())
	require.ErrorIs(t, err, backendErr)
}

// With a backend that always fails, Identity waits out the cache timeout, asks the backend
// itself and returns its error. The provisioning goroutine is then in its back-off, and
// Close must stop it there without another backend call.
func TestIdentityCacheTimeoutBackendErrorAndCloseDuringBackoff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		backendErr := errors.New("backend failure")
		var calls atomic.Int32
		c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
			calls.Add(1)
			return nil, nil, backendErr
		}, 1, &IdentityCacheOptions{CacheTimeout: 10 * time.Millisecond})

		_, _, err := c.Identity(t.Context())
		require.ErrorIs(t, err, backendErr)

		// One call from the provisioning goroutine, one from the timeout fallback; the
		// goroutine now sleeps in its 1s back-off.
		synctest.Wait()
		require.Equal(t, int32(2), calls.Load())

		// Close returns only once the goroutine has left its back-off.
		c.Close()
		require.Equal(t, int32(2), calls.Load(), "no backend call after Close")
		require.Equal(t, 0, c.CacheSize())
	})
}

// After a backend failure the provisioning goroutine backs off for a second and retries;
// the identity it then provisions is served from the cache.
func TestIdentityCacheProvisionRetriesAfterFailure(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		c := NewIdentityCache(func(context.Context) (view.Identity, []byte, error) {
			if calls.Add(1) == 1 {
				return nil, nil, errors.New("transient failure")
			}
			return []byte("hello world"), []byte("audit"), nil
		}, 1, &IdentityCacheOptions{CacheTimeout: time.Minute})
		defer c.Close()

		start := time.Now()
		id, audit, err := c.Identity(t.Context())
		require.NoError(t, err)
		require.Equal(t, view.Identity("hello world"), id)
		require.Equal(t, []byte("audit"), audit)
		// Served by the retry after the back-off, not by the one-minute timeout fallback.
		require.Equal(t, time.Second, time.Since(start))
		require.GreaterOrEqual(t, calls.Load(), int32(2))
	})
}

// A cancelled caller stops waiting for a cached identity instead of waiting out
// the cache timeout, and a zero-sized cache hands the caller's context to the
// backend.
func TestIdentityCacheHonoursContext(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		never := make(chan struct{})
		c := NewIdentityCache(func(ctx context.Context) (view.Identity, []byte, error) {
			select {
			case <-never:
			case <-ctx.Done():
			}
			return nil, nil, ctx.Err()
		}, 1, &IdentityCacheOptions{CacheTimeout: time.Hour})
		defer c.Close()

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err := c.Identity(ctx)
		require.ErrorIs(t, err, context.Canceled)
	})

	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "caller")
	disabled := NewIdentityCache(func(ctx context.Context) (view.Identity, []byte, error) {
		require.Equal(t, "caller", ctx.Value(key{}))
		return []byte("id"), nil, nil
	}, 0, nil)
	_, _, err := disabled.Identity(ctx)
	require.NoError(t, err)
}
