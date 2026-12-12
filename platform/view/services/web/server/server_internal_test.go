/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerTimeouts(t *testing.T) {
	t.Parallel()

	s := NewServer(Options{ListenAddress: "127.0.0.1:0"})
	assert.Equal(t, 10*time.Second, s.httpServer.ReadHeaderTimeout)
	assert.Equal(t, 10*time.Second, s.httpServer.ReadTimeout)
	assert.Equal(t, 2*time.Minute, s.httpServer.WriteTimeout)
	assert.Equal(t, 2*time.Minute, s.httpServer.IdleTimeout)
}

// startWithHandler serves h on a started server and issues one request, returning once h
// has been entered.
func startWithHandler(t *testing.T, h func(http.ResponseWriter, *http.Request)) *Server {
	t.Helper()
	s := NewServer(Options{ListenAddress: "127.0.0.1:0"})
	entered := make(chan struct{})
	s.RegisterHandler("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		h(w, r)
	}), NoClientAuth)
	require.NoError(t, s.Start())
	go func() {
		if resp, err := http.Get("http://" + s.Addr() + "/"); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered
	return s
}

func stopAsync(s *Server) <-chan error {
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background()) }()
	return stopped
}

func setGracePeriod(t *testing.T, grace time.Duration) {
	t.Helper()
	old := shutdownGracePeriod
	shutdownGracePeriod = grace
	t.Cleanup(func() { shutdownGracePeriod = old })
}

// http.Server.Shutdown does not track hijacked connections, so this covers the handler
// wait on its own.
func TestStopWaitsForHijackedHandler(t *testing.T) { //nolint:paralleltest // relies on shutdown timing
	release := make(chan struct{})
	s := startWithHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			defer func() { _ = conn.Close() }()
		}
		<-release
	})

	stopped := stopAsync(s)
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned before the handler did: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-stopped)
}

func TestStopCancelsHandlersAfterGracePeriod(t *testing.T) { //nolint:paralleltest // overrides the grace period
	setGracePeriod(t, 50*time.Millisecond)
	s := startWithHandler(t, func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	require.NoError(t, s.Stop(t.Context()))
}

// The deadline of the context caps the grace period too: Stop returns at the deadline, long
// before the default grace period has passed.
func TestStopGivesUpAtContextDeadline(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s := startWithHandler(t, func(http.ResponseWriter, *http.Request) { <-release })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := s.Stop(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "in-flight handlers still running")
	require.Less(t, time.Since(start), shutdownGracePeriod)
}

func TestStopRejectsRequestsOnceStopping(t *testing.T) {
	t.Parallel()

	s := NewServer(Options{ListenAddress: "127.0.0.1:0"})
	s.stopping = true
	rec := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

// An idle server stopped with a context that is already done reports no error: no handler
// is left running.
func TestStopIdleWithDoneContext(t *testing.T) {
	t.Parallel()

	s := NewServer(Options{ListenAddress: "127.0.0.1:0"})
	require.NoError(t, s.Start())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, s.Stop(ctx))
}
