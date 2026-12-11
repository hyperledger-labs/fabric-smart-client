/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"bytes"
	"context"
	stdio "io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/commpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/io"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// --- tests ---

// stopNode tears a test node down completely. P2PNode.Stop cancels the node
// context, closes the host and closes streams, but it never walks p.sessions --
// sessions close only through Session.Close or on their own. Without
// closing every session below, every session's tryStart goroutine outlives the
// test, which the package's goleak-guarded tests would eventually trip over.
func stopNode(t *testing.T, p *P2PNode) {
	t.Helper()
	t.Cleanup(func() {
		p.sessionsMutex.Lock()
		for _, session := range p.sessions {
			// closeInternal takes sessionsMutex to unregister the session.
			defer session.closeInternal()
		}
		p.sessionsMutex.Unlock()
		_ = p.Stop(context.Background())
	})
}

func TestMasterSession(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	session, err := p.MasterSession()
	require.NoError(t, err)
	require.NotNil(t, session)
	require.Equal(t, masterSession, session.Info().ID)

	// Calling MasterSession again returns the same session (idempotent).
	session2, err := p.MasterSession()
	require.NoError(t, err)
	require.Same(t, session, session2)
}

func TestNewSessionWithID(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	session, err := p.NewSessionWithID("sess-1", "ctx-1", "endpoint-1", []byte("pkid-1"))
	require.NoError(t, err)
	require.NotNil(t, session)
	require.Equal(t, "sess-1", session.Info().ID)
	require.Equal(t, "endpoint-1", session.Info().RemoteEndpoint)
	require.Equal(t, []byte("pkid-1"), session.Info().RemotePKID)
	// Caller is nil when created via NewSessionWithID.
	require.Nil(t, session.Info().Caller)
}

func TestNewResponderSession(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	caller := view.Identity("alice")
	msg := &view.Message{
		SessionID: "resp-sess",
		ContextID: "ctx-resp",
		Payload:   []byte("hello"),
	}

	session, err := p.NewResponderSession("resp-sess", "ctx-resp", "endpoint-resp", []byte("pkid-resp"), caller, msg)
	require.NoError(t, err)
	require.NotNil(t, session)
	require.Equal(t, "resp-sess", session.Info().ID)
	require.Equal(t, "endpoint-resp", session.Info().RemoteEndpoint)
	require.Equal(t, caller, session.Info().Caller)

	ch := session.Receive()
	select {
	case receivedMsg := <-ch:
		require.Equal(t, msg.Payload, receivedMsg.Payload)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for message")
	}
}

// dialCountingHost counts the streams the node opens.
type dialCountingHost struct {
	mockHost
	dials atomic.Int32
}

func (h *dialCountingHost) NewStream(ctx context.Context, info driver.StreamInfo) (driver.P2PStream, error) {
	h.dials.Add(1)
	return h.mockHost.NewStream(ctx, info)
}

// heldStream is a stream with the mock host's hash that stays open until closed and records
// what is written to it.
type heldStream struct {
	driver.P2PStream
	mu      sync.Mutex
	written bytes.Buffer
	closed  chan struct{}
	once    sync.Once
}

func newHeldStream() *heldStream { return &heldStream{closed: make(chan struct{})} }

func (*heldStream) Hash() driver.StreamHash     { return "hash" }
func (*heldStream) RemotePeerID() driver.PeerID { return "pkid" }
func (*heldStream) RemotePeerAddress() string   { return "ep" }
func (*heldStream) Context() context.Context    { return context.Background() }
func (s *heldStream) Read([]byte) (int, error)  { <-s.closed; return 0, stdio.EOF }
func (s *heldStream) Close() error              { s.once.Do(func() { close(s.closed) }); return nil }

func (s *heldStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.written.Write(p)
}

// packet decodes the one message written to s.
func (s *heldStream) packet(t *testing.T) *commpb.ViewPacket {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	packet := &commpb.ViewPacket{}
	require.NoError(t, io.NewVarintProtoReader(bytes.NewReader(s.written.Bytes()), 1024, 1024).ReadMsg(packet))
	return packet
}

// TestReplyErrorNeverDials checks that ReplyError only writes to a stream that already exists, so
// that a rejection never opens a connection to the peer it rejects.
func TestReplyErrorNeverDials(t *testing.T) {
	t.Parallel()

	h := &dialCountingHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	err = p.ReplyError(t.Context(), "sess", "ctx", "ep", []byte("pkid"), []byte("rejected"))
	require.ErrorIs(t, err, errStreamNotFound)
	require.Zero(t, h.dials.Load())

	stream := newHeldStream()
	p.handleIncomingStream(stream)
	require.NoError(t, p.ReplyError(t.Context(), "sess", "ctx", "ep", []byte("pkid"), []byte("rejected")))
	require.Zero(t, h.dials.Load())

	packet := stream.packet(t)
	assert.Equal(t, int32(view.ERROR), packet.Status)
	assert.Empty(t, packet.Caller)
	assert.Equal(t, "sess", packet.SessionID)
	assert.Equal(t, "ctx", packet.ContextID)
	assert.Equal(t, []byte("rejected"), packet.Payload)
}

// TestReplyError checks that ReplyError neither registers a session nor touches a
// registered one with the same ID, so that a rejection cannot disturb a responder that owns
// or is about to create that session.
func TestReplyError(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)
	p.handleIncomingStream(newHeldStream())

	owned, err := p.NewResponderSession("sess", "ctx", "ep", []byte("pkid"), view.Identity("alice"), nil)
	require.NoError(t, err)
	sessions := func() int {
		p.sessionsMutex.Lock()
		defer p.sessionsMutex.Unlock()
		return len(p.sessions)
	}
	before := sessions()

	require.NoError(t, p.ReplyError(t.Context(), "sess", "ctx", "ep", []byte("pkid"), []byte("rejected")))
	require.NoError(t, p.ReplyError(t.Context(), "fresh", "ctx", "ep", []byte("pkid"), []byte("rejected")))

	require.Equal(t, before, sessions())
	require.False(t, owned.Info().Closed)
	again, err := p.NewResponderSession("sess", "ctx", "ep", []byte("pkid"), view.Identity("alice"), nil)
	require.NoError(t, err)
	require.Same(t, owned, again)
}

func TestNewSession(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	session, err := p.NewSession("myView", "ctx-new", "endpoint-new", []byte("pkid-new"))
	require.NoError(t, err)
	require.NotNil(t, session)
	// NewSession generates a random base64 session ID, so just verify it's non-empty.
	require.NotEmpty(t, session.Info().ID)
	require.Equal(t, "endpoint-new", session.Info().RemoteEndpoint)
	require.Equal(t, []byte("pkid-new"), session.Info().RemotePKID)

	session2, err := p.NewSession("myView", "ctx-new", "endpoint-new", []byte("pkid-new"))
	require.NoError(t, err)
	require.NotEqual(t, session.Info().ID, session2.Info().ID, "session IDs must be unique")
}

func TestGetOrCreateSession_ExistingSessionUpdatesFields(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	// Create initial session.
	s1, err := p.NewSessionWithID("sess-update", "ctx-1", "endpoint-1", []byte("pkid"))
	require.NoError(t, err)

	// Re-fetch with updated contextID and endpoint.
	s2, err := p.NewSessionWithID("sess-update", "ctx-2", "endpoint-2", []byte("pkid"))
	require.NoError(t, err)
	// Must be the same session object.
	require.Same(t, s1, s2)
	// Fields must have been updated.
	require.Equal(t, "endpoint-2", s2.Info().RemoteEndpoint)

	require.Empty(t, s2.Info().CallerViewID)
	// contextID is not exposed on view.SessionInfo; read it under the mutex that
	// getOrCreateSession and dispatchMessages write it under.
	require.Equal(t, "ctx-2", contextIDOf(t, s2))
}

// contextIDOf reads a session's contextID under its mutex.
func contextIDOf(t *testing.T, s view.Session) string {
	t.Helper()
	ns, ok := s.(*NetworkStreamSession)
	require.True(t, ok)
	ns.mutex.RLock()
	defer ns.mutex.RUnlock()
	return ns.contextID
}

func TestGetOrCreateSession_CallerMismatchReturnsError(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	// Create a session with caller "alice".
	msg := &view.Message{SessionID: "sess-mismatch", Payload: []byte("data")}
	_, err = p.NewResponderSession("sess-mismatch", "ctx", "ep", []byte("pk"), view.Identity("alice"), msg)
	require.NoError(t, err)

	// Re-fetch the same session with a different caller "bob" -- must fail.
	msg2 := &view.Message{SessionID: "sess-mismatch", Payload: []byte("data2")}
	_, err = p.NewResponderSession("sess-mismatch", "ctx-bob", "ep-bob", []byte("pk"), view.Identity("bob"), msg2)
	require.ErrorContains(t, err, "caller identity mismatch")

	// The rejected caller must not have altered the session it failed to claim.
	// Read the stored session directly: re-fetching it through getOrCreateSession
	// would itself rewrite the very fields under test.
	p.sessionsMutex.Lock()
	stored, in := p.sessions[computeInternalSessionID("sess-mismatch", []byte("pk"))]
	p.sessionsMutex.Unlock()
	require.True(t, in)
	require.Equal(t, view.Identity("alice"), stored.Info().Caller)
	require.Equal(t, "ep", stored.Info().RemoteEndpoint)
	require.Equal(t, "ctx", contextIDOf(t, stored))
}

// sessionKeys returns the internal keys of every session registered on p.
func sessionKeys(p *P2PNode) []string {
	p.sessionsMutex.Lock()
	defer p.sessionsMutex.Unlock()
	return slices.Collect(maps.Keys(p.sessions))
}

func TestCloseUnregistersOnlyThatSession(t *testing.T) {
	t.Parallel()

	h := &mockHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)

	target, err := p.NewSessionWithID("order-1", "ctx", "ep", []byte("pk"))
	require.NoError(t, err)
	// Same ID with another peer, and an ID that extends the target's: neither is the target.
	_, err = p.NewSessionWithID("order-1", "ctx", "ep", []byte("pk-other"))
	require.NoError(t, err)
	_, err = p.NewSessionWithID("order-10", "ctx", "ep", []byte("pk"))
	require.NoError(t, err)

	target.Close()

	require.True(t, target.Info().Closed)
	require.ElementsMatch(t, []string{
		computeInternalSessionID("order-1", []byte("pk-other")),
		computeInternalSessionID("order-10", []byte("pk")),
	}, sessionKeys(p))
}

func TestCloseDoesNotStallDispatcher(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		p, err := NewNode(t.Context(), &mockHost{}, &disabled.Provider{})
		require.NoError(t, err)
		stopNode(t, p)
		p.Start(t.Context())

		// Nobody reads slow, so closing it waits out the drain timeouts.
		slow := &NetworkStreamSession{
			node:       p,
			sessionID:  "slow",
			endpointID: []byte("pk"),
			incoming:   make(chan *view.Message),
			streams:    make(map[*streamHandler]struct{}),
			middleCh:   make(chan *view.Message, 1),
			closing:    make(chan struct{}),
			closed:     make(chan struct{}),
		}
		require.True(t, slow.enqueue(&view.Message{Payload: []byte("held")}))
		require.Eventually(t, func() bool { return len(slow.middleCh) == 0 }, time.Second, time.Millisecond)
		slow.middleCh <- &view.Message{Payload: []byte("queued")}
		p.sessionsMutex.Lock()
		p.sessions[computeInternalSessionID("slow", []byte("pk"))] = slow
		p.sessionsMutex.Unlock()

		fast, err := p.NewSessionWithID("fast", "ctx", "ep", []byte("pk"))
		require.NoError(t, err)

		done := make(chan struct{})
		go func() {
			slow.Close()
			close(done)
		}()
		require.Eventually(t, slow.isClosing.Load, time.Second, time.Millisecond)

		start := time.Now()
		p.incomingMessages <- &messageWithStream{
			message: &view.Message{SessionID: "fast", FromPKID: []byte("pk"), Payload: []byte("fast-msg")},
			stream:  &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p},
		}
		select {
		case msg := <-fast.Receive():
			assert.Equal(t, "fast-msg", string(msg.Payload))
			assert.Less(t, time.Since(start), 300*time.Millisecond, "dispatcher waited for Close")
		case <-time.After(3 * time.Second):
			t.Fatal("fast message not delivered")
		}
		<-done
		assert.True(t, slow.isClosed())
	})
}

// TestClose_PeerChosenIDLeavesOtherSessionsOpen covers a remote peer that picks the SessionID of
// its message. Disposing the responder context closes the responder session for that message. No
// choice of ID may close or unregister the master session or a session that belongs to another
// peer.
func TestClose_PeerChosenIDLeavesOtherSessionsOpen(t *testing.T) {
	t.Parallel()

	const victimID = "Qk9CLXNlc3Npb24="
	for _, attackerID := range []string{"", "m", masterSession, victimID} {
		t.Run("sessionID="+attackerID, func(t *testing.T) {
			t.Parallel()

			p, err := NewNode(t.Context(), &mockHost{}, &disabled.Provider{})
			require.NoError(t, err)
			stopNode(t, p)

			master, err := p.MasterSession()
			require.NoError(t, err)
			victim, err := p.NewResponderSession(victimID, "ctx-victim", "ep-victim", []byte("pkid-victim"), view.Identity("victim"), nil)
			require.NoError(t, err)

			attackerMsg := &view.Message{SessionID: attackerID, ContextID: "ctx-attacker", Payload: []byte("x")}
			attacker, err := p.NewResponderSession(attackerID, "ctx-attacker", "ep-attacker", []byte("pkid-attacker"), view.Identity("attacker"), attackerMsg)
			require.NoError(t, err)

			// What view.Context.Dispose does when the attacker's responder context is deleted.
			attacker.Close()

			assert.True(t, attacker.Info().Closed)
			assert.False(t, master.Info().Closed, "master session must stay open")
			assert.False(t, victim.Info().Closed, "another peer's session must stay open")
			require.ElementsMatch(t, []string{
				computeInternalSessionID(masterSession, []byte{}),
				computeInternalSessionID(victimID, []byte("pkid-victim")),
			}, sessionKeys(p))
		})
	}
}
