/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// closeBlockingHost is a host whose Close blocks until release is closed, as a websocket host
// does while its server shuts down.
type closeBlockingHost struct {
	mockHost
	release chan struct{}
}

func (h *closeBlockingHost) Close() error {
	<-h.release
	return nil
}

func TestStopReturnsAtContextDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := &closeBlockingHost{release: make(chan struct{})}
		p, err := NewNode(t.Context(), h, &disabled.Provider{})
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		require.ErrorIs(t, p.Stop(ctx), context.DeadlineExceeded)
		assert.Equal(t, time.Second, time.Since(start))

		close(h.release)
		require.NoError(t, p.Stop(t.Context())) // the teardown finishes once the host has closed
	})
}

// Cancelling the context passed to Start begins the teardown; a Stop that comes after it
// still waits for that teardown to finish.
func TestStopWaitsForTeardownStartedByCancel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := &closeBlockingHost{release: make(chan struct{})}
		p, err := NewNode(t.Context(), h, &disabled.Provider{})
		require.NoError(t, err)
		startCtx, cancelStart := context.WithCancel(t.Context())
		p.Start(startCtx)
		cancelStart()
		synctest.Wait() // the teardown is blocked closing the host

		stopped := make(chan struct{})
		go func() {
			assert.NoError(t, p.Stop(t.Context()))
			close(stopped)
		}()
		synctest.Wait()
		select {
		case <-stopped:
			t.Fatal("Stop returned while the host was still closing")
		default:
		}

		close(h.release)
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Fatal("Stop did not return once the teardown finished")
		}
	})
}
