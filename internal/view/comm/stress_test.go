/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// TestLargeMessages verifies that the system can handle messages up to the 10MB limit.
func TestLargeMessages(t *testing.T) {
	t.Parallel()
	require.NoError(t, logging.Init(logging.Config{LogSpec: "error"}))
	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })

	// 5MB Message
	t.Run("5MB Payload", func(t *testing.T) {
		t.Parallel()
		runLargeMessageTest(t, p, 5*1024*1024)
	})

	// 9.9MB Message (To stay within the 10MB total message limit)
	t.Run("9.9MB Payload", func(t *testing.T) {
		t.Parallel()
		runLargeMessageTest(t, p, 9900*1024)
	})
}

func runLargeMessageTest(t *testing.T, p *P2PNode, size int) {
	t.Helper()
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte(i % 256)
	}

	session, err := p.getOrCreateSession("large-sess", "addr", "ctx", "view", nil, []byte("large-peer"), nil, false)
	require.NoError(t, err)

	err = session.Send(t.Context(), payload)
	assert.NoError(t, err)
}

// TestDroppedMessagesMetricValidation verifies that the DroppedMessages metric
// correctly tracks messages lost due to buffer saturation.
func TestDroppedMessagesMetricValidation(t *testing.T) { //nolint:paralleltest
	synctest.Test(t, func(t *testing.T) {
		require.NoError(t, logging.Init(logging.Config{LogSpec: "error"}))

		// Create a node with a custom metrics provider to inspect the counter
		metricsProvider := &mockMetricsProvider{counter: &mockCounter{}}
		h := &mockHost{}
		p, err := NewNode(t.Context(), h, metricsProvider)
		require.NoError(t, err)
		stopNode(t, p)
		p.Start(t.Context())

		// 1. Test drop in dispatchMessages (master session full)
		masterSess := &NetworkStreamSession{
			node:            p,
			endpointID:      []byte{},
			endpointAddress: "",
			contextID:       "",
			sessionID:       masterSession,
			incoming:        make(chan *view.Message),
			streams:         make(map[*streamHandler]struct{}),
			middleCh:        make(chan *view.Message),
			closing:         make(chan struct{}),
			closed:          make(chan struct{}),
		}
		p.sessionsMutex.Lock()
		p.sessions[computeInternalSessionID(masterSession, []byte{})] = masterSess
		p.sessionsMutex.Unlock()
		// Close it to force drop in dispatchMessages
		masterSess.isClosing.Store(true)
		close(masterSess.closed)

		startDrops := metricsProvider.counter.val.Load()

		// Send a message for an unknown session to trigger dispatcher drop
		p.incomingMessages <- &messageWithStream{
			message: &view.Message{SessionID: "unknown"},
			stream:  &streamHandler{},
		}

		assert.Eventually(t, func() bool {
			return metricsProvider.counter.val.Load() > startDrops
		}, 2*time.Second, 10*time.Millisecond, "DroppedMessages metric did not increment in dispatcher")

		// 2. Test drop in dispatchMessages (session full)
		session := &NetworkStreamSession{
			node:            p,
			endpointID:      []byte("peer2"),
			endpointAddress: "addr",
			contextID:       "ctx",
			sessionID:       "drop-test-2",
			incoming:        make(chan *view.Message), // UNBUFFERED - will block tryStart
			streams:         make(map[*streamHandler]struct{}),
			middleCh:        make(chan *view.Message, 1),
			closing:         make(chan struct{}),
			closed:          make(chan struct{}),
		}
		p.sessionsMutex.Lock()
		p.sessions[computeInternalSessionID("drop-test-2", []byte("peer2"))] = session
		p.sessionsMutex.Unlock()

		// Start tryStart - it will immediately block trying to move messages from middleCh to incoming
		session.tryStart()

		// Fill middleCh (size 1) once tryStart holds clog-1, blocked on session.incoming
		session.middleCh <- &view.Message{Payload: []byte("clog-1")}
		require.Eventually(t, func() bool { return len(session.middleCh) == 0 }, time.Second, time.Millisecond)
		session.middleCh <- &view.Message{Payload: []byte("clog-2")}

		startDrops = metricsProvider.counter.val.Load()
		p.incomingMessages <- &messageWithStream{
			message: &view.Message{SessionID: "drop-test-2", FromPKID: []byte("peer2"), Payload: []byte("msg")},
			stream:  &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p},
		}

		assert.Eventually(t, func() bool {
			return metricsProvider.counter.val.Load() == startDrops+1
		}, 2*time.Second, 10*time.Millisecond, "DroppedMessages metric did not increment once in dispatcher")
		assert.Eventually(t, session.isClosed, 3*time.Second, 10*time.Millisecond, "full session not closed")
	})
}

// TestConcurrentSendAndClose ensures no panics occur when closing a session
// while multiple goroutines are actively sending.
func TestConcurrentSendAndClose(t *testing.T) { //nolint:paralleltest
	require.NoError(t, logging.Init(logging.Config{LogSpec: "error"}))
	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	defer func() { _ = p.Stop(context.Background()) }()

	session, err := p.getOrCreateSession("stress-sess", "addr", "ctx", "view", nil, []byte("stress-peer"), nil, false)
	require.NoError(t, err)

	numSenders := 20
	msgsPerSender := 100
	var wg sync.WaitGroup
	wg.Add(numSenders)

	for i := range numSenders {
		go func(id int) {
			defer wg.Done()
			for j := range msgsPerSender {
				_ = session.Send(t.Context(), fmt.Appendf(nil, "msg-%d-%d", id, j))
			}
		}(i)
	}

	// Close the session in the middle of the stress
	time.Sleep(10 * time.Millisecond)
	session.Close()

	wg.Wait()
}

// TestRecipientOversizedRejection verifies that the recipient immediately closes
// the connection when receiving a length prefix exceeding the 10MB limit.
func TestRecipientOversizedRejection(t *testing.T) { //nolint:paralleltest
	require.NoError(t, logging.Init(logging.Config{LogSpec: "error"}))
	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	defer func() { _ = p.Stop(context.Background()) }()
	// Create a mock stream that sends an 11MB length prefix
	done := make(chan struct{})
	ms := &mockOversizedStream{
		ctx:     t.Context(),
		onClose: func() { close(done) },
	}

	// Manually trigger the incoming stream handler
	p.handleIncomingStream(ms)

	select {
	case <-done:
		// Success: the stream was closed by the handler
	case <-time.After(2 * time.Second):
		t.Fatal("Timeout: Recipient did not close the connection after receiving oversized length prefix")
	}
}

type mockOversizedStream struct {
	mockStream
	onClose func()
}

func (*mockOversizedStream) Read(p []byte) (int, error) {
	// Send a varint for 11MB (11 * 1024 * 1024 = 11534336)
	// Varint for 11534336 is [0x80, 0x80, 0xBF, 0x05]
	oversizedVarint := []byte{0x80, 0x80, 0xBF, 0x05}
	n := copy(p, oversizedVarint)
	return n, nil
}

func (m *mockOversizedStream) Close() error {
	m.onClose()
	return nil
}

type mockMetricsProvider struct {
	disabled.Provider
	counter *mockCounter
}

func (m *mockMetricsProvider) NewCounter(opts metrics.CounterOpts) metrics.Counter {
	if opts.Name == "dropped_messages" {
		return m.counter
	}
	return m.Provider.NewCounter(opts)
}

type mockCounter struct {
	val atomic.Int64
}

func (m *mockCounter) Inc()                             { m.val.Add(1) }
func (m *mockCounter) Add(delta float64)                { m.val.Add(int64(delta)) }
func (m *mockCounter) With(_ ...string) metrics.Counter { return m }
