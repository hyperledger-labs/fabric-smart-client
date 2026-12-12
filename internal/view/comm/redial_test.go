/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// retiringHost records the peers it was asked to retire.
type retiringHost struct {
	mockHost
	mu      sync.Mutex
	retired []driver.PeerID
}

func (h *retiringHost) Retire(peerID driver.PeerID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retired = append(h.retired, peerID)
}

func (h *retiringHost) get() []driver.PeerID {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]driver.PeerID(nil), h.retired...)
}

// A draining peer's refusal of a session this node opened retires the host's connections to
// that peer, so the next session dials again, and still reaches the session; another error,
// an error a peer's view sent (it has a caller), or a refusal on a session this node does not
// know, retires nothing.
func TestRedialAfterDraining(t *testing.T) {
	t.Parallel()
	h := &retiringHost{}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	stopNode(t, p)
	p.Start(t.Context())

	s, err := newSessionWithID(p, "s", "ctx", "ep", []byte("bob"))
	require.NoError(t, err)
	deliver := func(sessionID string, status int32, payload string) {
		p.incomingMessages <- &messageWithStream{
			message: &view.Message{SessionID: sessionID, FromPKID: []byte("bob"), Status: status, Payload: []byte(payload)},
			stream:  &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p},
		}
	}

	deliver("s", view.ERROR, "busy: too many concurrent responders for this peer")
	<-s.Receive()
	deliver("unknown", view.ERROR, DrainingPrefix+"node is draining")
	deliver("s", view.OK, DrainingPrefix+"a payload, not a refusal")
	<-s.Receive()
	p.incomingMessages <- &messageWithStream{
		message: &view.Message{SessionID: "s", FromPKID: []byte("bob"), Caller: "app/View", Status: view.ERROR, Payload: []byte(DrainingPrefix + "sent by a view")},
		stream:  &streamHandler{stream: &mockStream{ctx: t.Context()}, node: p},
	}
	<-s.Receive()
	assert.Empty(t, h.get())

	deliver("s", view.ERROR, DrainingPrefix+"node is draining")
	select {
	case msg := <-s.Receive():
		assert.Equal(t, DrainingPrefix+"node is draining", string(msg.Payload))
	case <-time.After(3 * time.Second):
		t.Fatal("the refusal did not reach the session")
	}
	assert.Equal(t, []driver.PeerID{"bob"}, h.get())
}
