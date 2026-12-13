/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// recorder records lifecycle events in order.
type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) add(e string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) get() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// stoppingSDK records Stop calls, and whether its Start context was cancelled by then. stop,
// if set, runs in Stop with Stop's context, which stopCtx keeps.
type stoppingSDK struct {
	mockSDK
	name    string
	rec     *recorder
	stop    func(ctx context.Context)
	ctx     context.Context
	stopCtx context.Context
	err     error
}

func (s *stoppingSDK) Start(ctx context.Context) error {
	s.ctx = ctx
	return nil
}

func (s *stoppingSDK) Stop(ctx context.Context) error {
	s.stopCtx = ctx
	if s.stop != nil {
		s.stop(ctx)
	}
	if s.ctx.Err() == nil {
		s.rec.add("stop " + s.name + " before cancel")
		return nil
	}
	s.rec.add("stop " + s.name)
	return s.err
}

// drainer records Drain, and blocks it until release is closed or ctx is done.
type drainer struct {
	rec     *recorder
	entered chan struct{}
	release chan struct{}
}

func (d *drainer) Drain(ctx context.Context) error {
	d.rec.add("drain")
	close(d.entered)
	select {
	case <-d.release:
		return nil
	case <-ctx.Done():
		d.rec.add("drain cancelled")
		return ctx.Err()
	}
}

func newDrainer(rec *recorder) *drainer {
	return &drainer{rec: rec, entered: make(chan struct{}), release: make(chan struct{})}
}

func TestNode_Stop_DrainsThenCancelsThenStopsInReverse(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	n := newTestNode()
	d := newDrainer(rec)
	require.NoError(t, n.RegisterService(d))
	a := &stoppingSDK{name: "a", rec: rec}
	require.NoError(t, n.InstallSDK(a))
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "b", rec: rec}))
	require.NoError(t, n.Start(t.Context()))

	stopped := make(chan struct{})
	go func() {
		assert.NoError(t, n.Stop(t.Context()))
		close(stopped)
	}()
	<-d.entered
	require.Equal(t, []string{"drain"}, rec.get(), "nothing is stopped while draining")
	require.NoError(t, a.ctx.Err(), "the node context is not cancelled while draining")
	close(d.release)
	<-stopped

	require.Equal(t, []string{"drain", "stop b", "stop a"}, rec.get())
}

func TestNode_Stop_CancelledContextSkipsDrain(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	n := newTestNode()
	d := newDrainer(rec)
	require.NoError(t, n.RegisterService(d))
	a := &stoppingSDK{name: "a", rec: rec}
	require.NoError(t, n.InstallSDK(a))
	require.NoError(t, n.Start(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- n.Stop(ctx) }()
	<-d.entered
	cancel()
	select {
	case err := <-stopped:
		require.ErrorIs(t, err, context.Canceled, "Stop reports that it was cut short")
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return once its context was cancelled")
	}
	require.Equal(t, []string{"drain", "drain cancelled", "stop a"}, rec.get())
	require.ErrorIs(t, a.stopCtx.Err(), context.Canceled, "the SDKs get the cancelled context")
}

func TestNode_Stop_SecondCallWaitsForFirst(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	n := newTestNode()
	d := newDrainer(rec)
	require.NoError(t, n.RegisterService(d))
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "a", rec: rec}))
	require.NoError(t, n.Start(t.Context()))

	go func() { _ = n.Stop(t.Context()) }()
	<-d.entered
	second := make(chan struct{})
	go func() {
		assert.NoError(t, n.Stop(t.Context()))
		close(second)
	}()
	select {
	case <-second:
		t.Fatal("the second Stop returned while the first was draining")
	case <-time.After(100 * time.Millisecond):
	}
	close(d.release)
	<-second
	require.Equal(t, []string{"drain", "stop a"}, rec.get())
}

func TestNode_Stop_SDKWithoutStopperIsCancelled(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	sdk := &countingSDK{}
	require.NoError(t, n.InstallSDK(sdk))
	require.NoError(t, n.Start(t.Context()))
	require.NotPanics(t, func() { _ = n.Stop(t.Context()) })
	require.ErrorIs(t, sdk.ctx.Err(), context.Canceled)
}

// The SDKs get a context that ends at the teardown timeout, and Stop returns releaseGrace
// later even if an SDK ignores it.
func TestNode_Stop_BoundedByTeardownTimeout(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	n.config = fixedTimeouts{teardown: 50 * time.Millisecond}
	release := make(chan struct{})
	defer close(release)
	sawDeadline := make(chan error, 1)
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "stuck", rec: &recorder{}, stop: func(ctx context.Context) {
		<-ctx.Done()
		sawDeadline <- ctx.Err()
		<-release // ignores the deadline from here on
	}}))
	require.NoError(t, n.Start(t.Context()))

	start := time.Now()
	require.ErrorIs(t, n.Stop(t.Context()), context.DeadlineExceeded)
	require.Less(t, time.Since(start), releaseGrace+time.Second)
	require.ErrorIs(t, <-sawDeadline, context.DeadlineExceeded)
}

// The deadline of the caller's context bounds the teardown below the teardown timeout.
func TestNode_Stop_BoundedByContextDeadline(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	release := make(chan struct{})
	defer close(release)
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "stuck", rec: &recorder{}, stop: func(context.Context) { <-release }}))
	require.NoError(t, n.Start(t.Context()))

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	require.ErrorIs(t, n.Stop(ctx), context.DeadlineExceeded)
	require.Less(t, time.Since(start), releaseGrace+time.Second)
}

// Stop returns the errors of the SDKs' Stop, joined, after stopping every SDK.
func TestNode_Stop_ReturnsSDKErrors(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	n := newTestNode()
	errA, errB := errors.New("a failed"), errors.New("b failed")
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "a", rec: rec, err: errA}))
	require.NoError(t, n.InstallSDK(&stoppingSDK{name: "b", rec: rec, err: errB}))
	require.NoError(t, n.Start(t.Context()))

	err := n.Stop(t.Context())
	require.ErrorIs(t, err, errA)
	require.ErrorIs(t, err, errB)
	require.Equal(t, []string{"stop b", "stop a"}, rec.get())
}

func TestShutdownTimeouts(t *testing.T) {
	t.Parallel()
	require.Equal(t, defaultShutdownTimeout, drainTimeout(nil))
	require.Equal(t, defaultShutdownTimeout, teardownTimeout(fixedTimeouts{}))
	require.Equal(t, time.Duration(0), drainTimeout(fixedTimeouts{drain: 0, set: true}))
	require.Equal(t, defaultShutdownTimeout, drainTimeout(fixedTimeouts{drain: -time.Second, set: true}))
	require.Equal(t, 2*time.Second, drainTimeout(fixedTimeouts{drain: 2 * time.Second, set: true}))
}

// fixedTimeouts is a ConfigService with the given shutdown timeouts. With set false, only a
// non-zero value counts as set.
type fixedTimeouts struct {
	drain, teardown time.Duration
	set             bool
}

func (f fixedTimeouts) IsSet(key string) bool {
	return f.set || f.GetDuration(key) != 0
}

func (fixedTimeouts) RawSubtree(string) (map[string]any, bool) { return nil, false }

func (fixedTimeouts) MergeConfig([]byte) error { return nil }

func (f fixedTimeouts) GetDuration(key string) time.Duration {
	if key == drainTimeoutKey {
		return f.drain
	}
	return f.teardown
}
