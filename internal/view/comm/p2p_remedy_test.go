/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/commpb"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

type mockHost struct {
	driver.P2PHost
}

func (*mockHost) PeerID() driver.PeerID {
	return "mock-peer"
}

func (*mockHost) Start(_ context.Context, _ func(stream driver.P2PStream)) error {
	return nil
}

func (*mockHost) Close() error {
	return nil
}

type mockStream struct {
	driver.P2PStream
	ctx context.Context
}

func (*mockStream) Hash() driver.StreamHash           { return "hash" }
func (*mockStream) Write(p []byte) (n int, err error) { return len(p), nil }
func (m *mockStream) Read(_ []byte) (n int, err error) {
	select {
	case <-m.ctx.Done():
		return 0, io.EOF
	case <-time.After(100 * time.Millisecond):
		return 0, io.EOF
	}
}
func (*mockStream) Close() error               { return nil }
func (m *mockStream) Context() context.Context { return m.ctx }

func (*mockHost) NewStream(ctx context.Context, _ driver.StreamInfo) (driver.P2PStream, error) {
	return &mockStream{ctx: ctx}, nil
}

func (*mockHost) StreamHash(_ driver.StreamInfo) driver.StreamHash {
	return "hash"
}

func TestDispatcherDoS(t *testing.T) { //nolint:paralleltest
	synctest.Test(t, func(t *testing.T) {
		require.NoError(t, logging.Init(logging.Config{
			LogSpec: "fsc.view.services.comm=error",
		}))

		smallBuffer := 2
		h := &mockHost{}
		p, err := NewNode(t.Context(), h, &disabled.Provider{})
		require.NoError(t, err)
		stopNode(t, p)

		// Create sessions MANUALLY to avoid the race in getOrCreateSession -> tryStart
		// we need these sessions to have small buffers
		createSession := func(id string, peerID []byte) *NetworkStreamSession {
			return &NetworkStreamSession{
				node:            p,
				endpointID:      peerID,
				endpointAddress: "addr",
				contextID:       "ctx",
				sessionID:       id,
				callerViewID:    "view",
				incoming:        make(chan *view.Message, smallBuffer),
				streams:         make(map[*streamHandler]struct{}),
				middleCh:        make(chan *view.Message, smallBuffer),
				closing:         make(chan struct{}),
				closed:          make(chan struct{}),
			}
		}

		// sessionSlow's consumer never drains it.
		sessionSlow := createSession("slow", []byte("slow-peer"))
		sessionFast := createSession("fast", []byte("fast-peer"))

		p.sessionsMutex.Lock()
		p.sessions[computeInternalSessionID("slow", []byte("slow-peer"))] = sessionSlow
		p.sessions[computeInternalSessionID("fast", []byte("fast-peer"))] = sessionFast
		p.sessionsMutex.Unlock()

		// NOW start them
		sessionSlow.tryStart()
		sessionFast.tryStart()

		sh := &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p}
		p.Start(t.Context())

		capacity := smallBuffer + 1 + smallBuffer
		for i := 0; i < capacity+1; i++ {
			p.incomingMessages <- &messageWithStream{
				message: &view.Message{
					SessionID: "slow",
					FromPKID:  []byte("slow-peer"),
					Payload:   fmt.Appendf(nil, "slow-%d", i),
				},
				stream: sh,
			}
		}

		p.incomingMessages <- &messageWithStream{
			message: &view.Message{
				SessionID: "fast",
				FromPKID:  []byte("fast-peer"),
				Payload:   []byte("fast-msg"),
			},
			stream: sh,
		}

		start := time.Now()
		select {
		case msg := <-sessionFast.Receive():
			assert.Equal(t, "fast-msg", string(msg.Payload))
			assert.Less(t, time.Since(start), 500*time.Millisecond, "fast session held up by slow session")
		case <-time.After(2 * time.Second):
			t.Fatal("TIMED OUT: Fast session blocked by slow session!")
		}
		// The overflow closes the slow session.
		assert.Eventually(t, sessionSlow.isClosed, 3*time.Second, 10*time.Millisecond)
	})
}

func TestMasterSessionDoSProtection(t *testing.T) { //nolint:paralleltest
	require.NoError(t, logging.Init(logging.Config{
		LogSpec: "fsc.view.services.comm=error",
	}))

	h := &mockHost{}
	p, err := NewNode(context.Background(), h, &disabled.Provider{})
	require.NoError(t, err)

	// Create a legitimate session
	sessionFast := &NetworkStreamSession{
		node:            p,
		endpointID:      []byte("fast-peer"),
		endpointAddress: "addr",
		contextID:       "ctx",
		sessionID:       "fast",
		callerViewID:    "view",
		incoming:        make(chan *view.Message, 10),
		streams:         make(map[*streamHandler]struct{}),
		middleCh:        make(chan *view.Message, 10),
		closing:         make(chan struct{}),
		closed:          make(chan struct{}),
	}

	// Create a master session with tiny buffer
	masterSess := &NetworkStreamSession{
		node:            p,
		endpointID:      []byte{},
		endpointAddress: "",
		contextID:       "",
		sessionID:       masterSession,
		callerViewID:    "",
		incoming:        make(chan *view.Message, 1),
		streams:         make(map[*streamHandler]struct{}),
		middleCh:        make(chan *view.Message, 1),
		closing:         make(chan struct{}),
		closed:          make(chan struct{}),
	}

	p.sessionsMutex.Lock()
	p.sessions[computeInternalSessionID("fast", []byte("fast-peer"))] = sessionFast
	p.sessions[computeInternalSessionID(masterSession, []byte{})] = masterSess
	p.sessionsMutex.Unlock()

	sessionFast.tryStart()
	masterSess.tryStart()

	// Fill the master session queue
	masterSess.middleCh <- &view.Message{Payload: []byte("clogger-1")}
	masterSess.middleCh <- &view.Message{Payload: []byte("clogger-2")}
	masterSess.middleCh <- &view.Message{Payload: []byte("clogger-3")} // Master is now full (incoming=1, tryStart blocked, middleCh=1)

	sh := &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p}
	p.Start(t.Context())

	// Attacker sends messages for unknown sessions to the full master session.
	for i := range 10 {
		p.incomingMessages <- &messageWithStream{
			message: &view.Message{
				SessionID: fmt.Sprintf("unknown-%d", i),
				FromPKID:  []byte("attacker"),
				Payload:   []byte("clog"),
			},
			stream: sh,
		}
	}

	// SEND a legitimate message.
	start := time.Now()
	p.incomingMessages <- &messageWithStream{
		message: &view.Message{
			SessionID: "fast",
			FromPKID:  []byte("fast-peer"),
			Payload:   []byte("fast-msg"),
		},
		stream: sh,
	}

	select {
	case msg := <-sessionFast.Receive():
		assert.Equal(t, "fast-msg", string(msg.Payload))
		assert.Less(t, time.Since(start), 500*time.Millisecond, "fast session held up by the full master session")
	case <-time.After(2 * time.Second):
		t.Fatal("TIMED OUT: Fast session still blocked by clogged master session!")
	}
	// Closing the master session would stop the node accepting new sessions.
	assert.False(t, masterSess.isClosing.Load(), "master session closed on overflow")
}

func TestStreamLeak(t *testing.T) { //nolint:paralleltest
	require.NoError(t, logging.Init(logging.Config{
		LogSpec: "fsc.view.services.comm=error",
	}))

	h := &mockHost{}
	p, err := NewNode(context.Background(), h, &disabled.Provider{})
	require.NoError(t, err)

	session, err := p.getOrCreateSession("sess1", "addr", "ctx", "view", nil, []byte("peer1"), nil, false)
	require.NoError(t, err)

	err = session.Send(t.Context(), []byte("hello"))
	require.NoError(t, err)

	p.streamsMutex.RLock()
	require.Len(t, p.streams["hash"], 1)
	sh := p.streams["hash"][0]
	p.streamsMutex.RUnlock()

	session.mutex.RLock()
	_, found := session.streams[sh]
	session.mutex.RUnlock()
	assert.True(t, found, "Session should track the sending stream")
	assert.Equal(t, int64(1), sh.refCtr.Load())

	session.Close()
	assert.Equal(t, int64(0), sh.refCtr.Load(), "refCtr should be 0 after session close")
}

type sharedStreamsHost struct {
	mockHost
}

func (*sharedStreamsHost) SharedStreams() bool { return true }

func TestReleaseClosesOnlyUnsharedStreams(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		host       driver.P2PHost
		wantClosed bool
	}{
		{name: "per-session streams", host: &mockHost{}, wantClosed: true},
		{name: "shared streams", host: &sharedStreamsHost{}, wantClosed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, err := NewNode(t.Context(), tc.host, &disabled.Provider{})
			require.NoError(t, err)

			session, err := p.getOrCreateSession("sess1", "addr", "ctx", "view", nil, []byte("peer1"), nil, false)
			require.NoError(t, err)
			require.NoError(t, session.Send(t.Context(), []byte("hello")))

			p.streamsMutex.RLock()
			require.Len(t, p.streams["hash"], 1)
			sh := p.streams["hash"][0]
			p.streamsMutex.RUnlock()

			session.Close()
			assert.Zero(t, sh.refCtr.Load())
			assert.Equal(t, tc.wantClosed, sh.isClosed())
		})
	}
}

// slowSharedHost is a sharedStreamsHost whose dial takes long enough for concurrent senders to
// miss the stream cache together. It counts the streams it opens.
type slowSharedHost struct {
	sharedStreamsHost
	dials atomic.Int32
}

func (h *slowSharedHost) NewStream(context.Context, driver.StreamInfo) (driver.P2PStream, error) {
	h.dials.Add(1)
	time.Sleep(50 * time.Millisecond)
	return newHeldStream(), nil
}

// Concurrent first sends to a peer of a shared-streams host open one stream, not one each.
func TestConcurrentFirstSendsShareOneStream(t *testing.T) {
	t.Parallel()
	h := &slowSharedHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			assert.NoError(t, p.sendTo(t.Context(), driver.StreamInfo{RemotePeerID: "peer"}, &commpb.ViewPacket{}, nil))
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), h.dials.Load())
	_ = p.Stop(context.Background())
}

// A sender that missed the stream cache while another sender's dial was in flight, and asks
// for a stream only after that dial ended, gets the stream the dial opened instead of dialing
// again: the dial sharing forgets a dial once it ends.
func TestLateFirstSendReusesTheDialedStream(t *testing.T) {
	t.Parallel()
	h := &slowSharedHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	info := driver.StreamInfo{RemotePeerID: "peer"}
	hash := h.StreamHash(info)

	first, err := p.newOutgoingStream(t.Context(), info, hash)
	require.NoError(t, err)
	late, err := p.newOutgoingStream(t.Context(), info, hash)
	require.NoError(t, err)

	require.Same(t, first, late)
	require.Equal(t, int32(1), h.dials.Load())
}

// brokenWriteStream is a held stream whose writes fail while it still reads, as a stream whose
// write side broke before its read loop noticed.
type brokenWriteStream struct{ *heldStream }

func (*brokenWriteStream) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// firstBrokenHost is a sharedStreamsHost whose first stream fails its writes; the next ones work.
type firstBrokenHost struct {
	sharedStreamsHost
	dials atomic.Int32
}

func (h *firstBrokenHost) NewStream(context.Context, driver.StreamInfo) (driver.P2PStream, error) {
	if h.dials.Add(1) == 1 {
		return &brokenWriteStream{newHeldStream()}, nil
	}
	return newHeldStream(), nil
}

// A send whose cached streams all fail to write opens a new stream, rather than reusing the one
// it just failed on.
func TestSendAfterCachedStreamsFailDialsAgain(t *testing.T) {
	t.Parallel()
	h := &firstBrokenHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	info := driver.StreamInfo{RemotePeerID: "peer"}
	_, err = p.newOutgoingStream(t.Context(), info, h.StreamHash(info))
	require.NoError(t, err)

	require.NoError(t, p.sendTo(t.Context(), info, &commpb.ViewPacket{}, nil))
	require.Equal(t, int32(2), h.dials.Load())
}

func TestDispatcherSkipsLeaseOnClosingSession(t *testing.T) {
	t.Parallel()

	metricsProvider := &mockMetricsProvider{counter: &mockCounter{}}
	p, err := NewNode(context.Background(), &mockHost{}, metricsProvider)
	require.NoError(t, err)

	// A closing session has already released its streams, so a lease taken now would leak.
	session := &NetworkStreamSession{
		node:      p,
		sessionID: "closing",
		incoming:  make(chan *view.Message, 1),
		streams:   make(map[*streamHandler]struct{}),
		middleCh:  make(chan *view.Message, 1),
		closing:   make(chan struct{}),
		closed:    make(chan struct{}),
	}
	session.isClosing.Store(true)
	p.sessionsMutex.Lock()
	p.sessions[computeInternalSessionID("closing", []byte("peer"))] = session
	p.sessionsMutex.Unlock()

	sh := &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p}
	p.Start(t.Context())
	p.incomingMessages <- &messageWithStream{
		message: &view.Message{SessionID: "closing", FromPKID: []byte("peer"), Payload: []byte("msg")},
		stream:  sh,
	}

	// The drop shows the dispatcher has handled the message.
	require.Eventually(t, func() bool { return metricsProvider.counter.val.Load() == 1 }, time.Second, time.Millisecond)
	session.mutex.Lock()
	defer session.mutex.Unlock()
	assert.Empty(t, session.streams)
	assert.Zero(t, sh.refCtr.Load())
}

func TestSendSkipsLeaseOnClosingSession(t *testing.T) {
	t.Parallel()

	p, err := NewNode(context.Background(), &mockHost{}, &disabled.Provider{})
	require.NoError(t, err)
	session, err := p.getOrCreateSession("sess1", "addr", "ctx", "view", nil, []byte("peer1"), nil, false)
	require.NoError(t, err)

	// A closing session has already released its streams, so a lease taken now would leak.
	session.isClosing.Store(true)
	info := driver.StreamInfo{SessionID: "sess1"}
	// The first send opens a stream, the second reuses it.
	require.NoError(t, p.sendTo(t.Context(), info, &commpb.ViewPacket{}, session))
	require.NoError(t, p.sendTo(t.Context(), info, &commpb.ViewPacket{}, session))

	p.streamsMutex.RLock()
	require.Len(t, p.streams["hash"], 1)
	sh := p.streams["hash"][0]
	p.streamsMutex.RUnlock()
	session.mutex.RLock()
	defer session.mutex.RUnlock()
	assert.Empty(t, session.streams)
	assert.Zero(t, sh.refCtr.Load())
}
