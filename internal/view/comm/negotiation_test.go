/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"bytes"
	"context"
	stdio "io"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/commpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/io"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// preambleStream is a stream to peer that carries pre and blocks reads until closed.
type preambleStream struct {
	driver.P2PStream
	peer, hash string
	pre        *preamblepb.Preamble
	ctx        context.Context
	cancel     context.CancelFunc
}

func newPreambleStream(peer, hash string, pre *preamblepb.Preamble) *preambleStream {
	ctx, cancel := context.WithCancel(context.Background())
	return &preambleStream{peer: peer, hash: hash, pre: pre, ctx: ctx, cancel: cancel}
}

func (s *preambleStream) RemotePeerID() driver.PeerID    { return s.peer }
func (*preambleStream) RemotePeerAddress() string        { return "addr" }
func (s *preambleStream) Hash() driver.StreamHash        { return s.hash }
func (s *preambleStream) Context() context.Context       { return s.ctx }
func (s *preambleStream) Preamble() *preamblepb.Preamble { return s.pre }
func (*preambleStream) Write(p []byte) (int, error)      { return len(p), nil }
func (s *preambleStream) Close() error                   { s.cancel(); return nil }
func (s *preambleStream) Read([]byte) (int, error)       { <-s.ctx.Done(); return 0, stdio.EOF }

// preambleHost opens streams that carry pre, as the peer's preamble, and record what is written.
type preambleHost struct {
	mockHost
	pre     *preamblepb.Preamble
	mu      sync.Mutex
	written bytes.Buffer
	opened  int
}

func (h *preambleHost) NewStream(_ context.Context, info driver.StreamInfo) (driver.P2PStream, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opened++
	return &recordingStream{preambleStream: newPreambleStream(info.RemotePeerID, "hash", h.pre), h: h}, nil
}

func (*preambleHost) StreamHash(driver.StreamInfo) driver.StreamHash { return "hash" }

// packets decodes what was written to the host's streams.
func (h *preambleHost) packets(t *testing.T) []*commpb.ViewPacket {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	r := io.NewVarintProtoReader(bytes.NewReader(h.written.Bytes()), 1024, 1<<20)
	var out []*commpb.ViewPacket
	for {
		p := &commpb.ViewPacket{}
		if err := r.ReadMsg(p); err != nil {
			return out
		}
		out = append(out, p)
	}
}

type recordingStream struct {
	*preambleStream
	h *preambleHost
}

func (s *recordingStream) Write(p []byte) (int, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	return s.h.written.Write(p)
}

func newInitiatorSession(t *testing.T, peer *preamblepb.Preamble) (*NetworkStreamSession, *preambleHost) {
	t.Helper()
	h := &preambleHost{pre: peer}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	s, err := p.NewSession("app/Initiator", "ctx", "addr", []byte("peer"))
	require.NoError(t, err)
	return s.(*NetworkStreamSession), h
}

func peerWith(ranges ...*preamblepb.ComponentRange) *preamblepb.Preamble {
	return &preamblepb.Preamble{FramingEpoch: preamble.FramingEpoch, Ranges: ranges}
}

// currentFabric are the fabric, chaguar and fabricx ranges of a peer of this release.
var currentFabric = []*preamblepb.ComponentRange{{Component: "fabric", Min: 2, Max: 2}, {Component: "chaguar", Min: 2, Max: 2}, {Component: "fabricx", Min: 2, Max: 2}}

// TestInitiatorNegotiates runs against the default components: view at {1, 1}, fabric, chaguar
// and fabricx at {2, 2}; the peer's range decides the version and whether one overlaps.
func TestInitiatorNegotiates(t *testing.T) {
	t.Parallel()

	t.Run("states the same versions and protocol on every message", func(t *testing.T) {
		t.Parallel()
		s, h := newInitiatorSession(t, peerWith(append([]*preamblepb.ComponentRange{{Component: "view", Min: 1, Max: 3}}, currentFabric...)...))
		s.SetProtocol("pingpong/ping")
		require.NoError(t, s.Send(t.Context(), []byte("one")))
		require.NoError(t, s.Send(t.Context(), []byte("two")))

		packets := h.packets(t)
		require.Len(t, packets, 2)
		for _, p := range packets {
			require.Equal(t, "pingpong/ping", p.GetProtocol())
			require.Equal(t, map[string]uint32{"view": 1, "fabric": 2, "chaguar": 2, "fabricx": 2}, statedVersions(t, p))
		}
		require.Equal(t, []byte("one"), packets[0].GetPayload(), "payload bytes are unchanged")
	})

	t.Run("Version before the first Send opens the stream and pins the result", func(t *testing.T) {
		t.Parallel()
		s, h := newInitiatorSession(t, nil)
		v, ok, err := s.Version(t.Context(), "view")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, uint32(1), v, "a peer without a preamble speaks version 1")
		require.Equal(t, 1, h.opened)
		err = s.Send(t.Context(), []byte("x"))
		require.EqualError(t, err, "component [fabric]: local [2, 2], peer [1, 1]: no common version", "an older release gets nothing")
		require.Equal(t, 1, h.opened, "Send reuses the stream negotiate opened")
		require.Empty(t, h.packets(t))

		s.Close()
		_, _, err = s.Version(t.Context(), "fabric")
		require.ErrorIs(t, err, session.ErrClosed)
	})

	t.Run("no overlap fails Version and every send with both ranges", func(t *testing.T) {
		t.Parallel()
		s, h := newInitiatorSession(t, peerWith(&preamblepb.ComponentRange{Component: "fabric", Min: 3, Max: 4}))
		_, _, err := s.Version(t.Context(), "fabric")
		require.ErrorIs(t, err, view.ErrNoCommonVersion)
		require.EqualError(t, err, "component [fabric]: local [2, 2], peer [3, 4]: no common version")
		v, err := view.SessionVersion(t.Context(), s, "view")
		require.NoError(t, err, "other components still negotiate")
		require.Equal(t, uint32(1), v)

		err = s.Send(t.Context(), []byte("x"))
		require.ErrorIs(t, err, view.ErrNoCommonVersion, "a peer that does not check versions must not get the payload")
		require.EqualError(t, err, "component [fabric]: local [2, 2], peer [3, 4]: no common version")
		require.ErrorIs(t, s.SendError(t.Context(), []byte("x")), view.ErrNoCommonVersion)
		require.Empty(t, h.packets(t), "nothing is written")
	})

	t.Run("a component this node does not have", func(t *testing.T) {
		t.Parallel()
		s, _ := newInitiatorSession(t, nil)
		_, ok, err := s.Version(t.Context(), "unknown")
		require.NoError(t, err)
		require.False(t, ok)
	})
}

// The Chaguar component negotiates version 2 with a peer that lists it as fabricx only (v0.31),
// under both names (this release) and as chaguar only (v1), in a binary with or without the
// Chaguar platform: the aliases are built in. The initiator states both names, and a responder
// reads a version stated under either.
func TestChaguarComponentNegotiates(t *testing.T) {
	t.Parallel()
	for name, chaguar := range map[string][]*preamblepb.ComponentRange{
		"v0.31": {{Component: "fabricx", Min: 2, Max: 2}},
		"both":  {{Component: "chaguar", Min: 2, Max: 2}, {Component: "fabricx", Min: 2, Max: 2}},
		"v1":    {{Component: "chaguar", Min: 2, Max: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, h := newInitiatorSession(t, peerWith(append([]*preamblepb.ComponentRange{
				{Component: "view", Min: 1, Max: 1},
				{Component: "fabric", Min: 2, Max: 2},
			}, chaguar...)...))
			for _, c := range []string{"chaguar", "fabricx"} {
				v, err := view.SessionVersion(t.Context(), s, c)
				require.NoError(t, err)
				require.Equal(t, uint32(2), v, c)
			}
			s.SetProtocol("pingpong/ping")
			require.NoError(t, s.Send(t.Context(), []byte("x")))
			packets := h.packets(t)
			require.Len(t, packets, 1)
			require.Equal(t, map[string]uint32{"view": 1, "fabric": 2, "chaguar": 2, "fabricx": 2}, statedVersions(t, packets[0]))
		})
	}

	p, err := NewNode(t.Context(), &mockHost{}, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	for _, stated := range []string{"fabricx", "chaguar"} {
		raw, err := preamble.EncodeVersions(map[string]uint32{"view": 1, "fabric": 2, stated: 2})
		require.NoError(t, err)
		r, err := p.NewResponderSession("stated-"+stated, "ctx", "addr", []byte("peer"), view.Identity("caller"), &view.Message{SessionID: "stated-" + stated, Versions: raw, Ctx: t.Context()})
		require.NoError(t, err)
		for _, c := range []string{"chaguar", "fabricx"} {
			v, err := view.SessionVersion(t.Context(), r, c)
			require.NoError(t, err)
			require.Equal(t, uint32(2), v, "%s stated as %s", c, stated)
		}
	}
}

// fabricAlias is a name a peer may use for the fabric component.
const fabricAlias = "fabric-alias"

func init() { preamble.RegisterComponentAlias(fabricAlias, "fabric") }

// A peer that names a component by its alias negotiates it, as initiator and as responder.
func TestComponentAliasNegotiates(t *testing.T) {
	t.Parallel()
	s, h := newInitiatorSession(t, peerWith(
		&preamblepb.ComponentRange{Component: fabricAlias, Min: 2, Max: 3},
		&preamblepb.ComponentRange{Component: "fabricx", Min: 2, Max: 2},
	))
	v, err := view.SessionVersion(t.Context(), s, "fabric")
	require.NoError(t, err)
	require.Equal(t, uint32(2), v)
	require.NoError(t, s.Send(t.Context(), nil))
	require.Equal(t, map[string]uint32{"view": 1, "fabric": 2, "chaguar": 2, "fabricx": 2}, statedVersions(t, h.packets(t)[0]), "the initiator states its own names")

	p, err := NewNode(t.Context(), &mockHost{}, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	raw, err := preamble.EncodeVersions(map[string]uint32{"view": 1, fabricAlias: 2})
	require.NoError(t, err)
	r, err := p.NewResponderSession("aliased", "ctx", "addr", []byte("peer"), view.Identity("caller"), &view.Message{SessionID: "aliased", Versions: raw, Ctx: t.Context()})
	require.NoError(t, err)
	v, err = view.SessionVersion(t.Context(), r, "fabric")
	require.NoError(t, err)
	require.Equal(t, uint32(2), v, "a version stated under the alias")
}

// TestInitiatorChoosesHighest changes the process-wide components, so it runs alone and restores
// them before the parallel tests of the package run.
func TestInitiatorChoosesHighest(t *testing.T) { //nolint:paralleltest
	require.NoError(t, preamble.SetComponents(append(slices.Clone(preamble.FSCComponents), preamble.Component{Name: "iou", Range: preamble.Range{Min: 1, Max: 3}})))
	t.Cleanup(func() { require.NoError(t, preamble.SetComponents(preamble.FSCComponents)) })

	peer := peerWith(append([]*preamblepb.ComponentRange{{Component: "iou", Min: 2, Max: 5}}, currentFabric...)...)
	s, h := newInitiatorSession(t, peer)
	v, err := view.SessionVersion(t.Context(), s, "iou")
	require.NoError(t, err)
	require.Equal(t, uint32(3), v, "the highest version in both ranges")
	require.NoError(t, s.Send(t.Context(), nil))
	require.Equal(t, uint32(3), statedVersions(t, h.packets(t)[0])["iou"])

	// Both nodes open a session by ID with NewSessionWithID; each negotiates on its own and
	// picks the same version from the other's preamble.
	h = &preambleHost{pre: peer}
	p, err := NewNode(t.Context(), h, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	byID, err := p.NewSessionWithID("agreed-id", "ctx", "addr", []byte("peer"))
	require.NoError(t, err)
	v, err = view.SessionVersion(t.Context(), byID, "iou")
	require.NoError(t, err)
	require.Equal(t, uint32(3), v, "a session opened by ID negotiates")
	require.NoError(t, byID.Send(t.Context(), nil))
	require.Equal(t, uint32(3), statedVersions(t, h.packets(t)[0])["iou"])
}

// statedVersions decodes the versions p states.
func statedVersions(t *testing.T, p *commpb.ViewPacket) map[string]uint32 {
	t.Helper()
	m, err := preamble.DecodeVersions(p.GetVersions())
	require.NoError(t, err)
	return m
}

func TestResponderVersions(t *testing.T) {
	t.Parallel()
	p, err := NewNode(t.Context(), &mockHost{}, &disabled.Provider{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Stop(context.Background()) })

	newResponder := func(id string, versions map[string]uint32) view.Session {
		var raw []byte
		if versions != nil {
			raw, err = preamble.EncodeVersions(versions)
			require.NoError(t, err)
		}
		msg := &view.Message{SessionID: id, Versions: raw, Ctx: t.Context()}
		s, err := p.NewResponderSession(id, "ctx", "addr", []byte("peer"), view.Identity("caller"), msg)
		require.NoError(t, err)
		return s
	}

	s := newResponder("stated", map[string]uint32{"view": 1})
	v, err := view.SessionVersion(t.Context(), s, "view")
	require.NoError(t, err)
	require.Equal(t, uint32(1), v)

	s = newResponder("old-initiator", nil)
	v, err = view.SessionVersion(t.Context(), s, "view")
	require.NoError(t, err)
	require.Equal(t, uint32(1), v, "an initiator that states nothing runs an older release, at version 1")
	_, err = view.SessionVersion(t.Context(), s, "fabric")
	require.EqualError(t, err, "component [fabric]: peer uses 1, local [2, 2]: no common version")

	s = newResponder("outside", map[string]uint32{"view": 2})
	_, err = view.SessionVersion(t.Context(), s, "view")
	require.ErrorIs(t, err, view.ErrNoCommonVersion)

	s = newResponder("no-overlap", map[string]uint32{"view": 0})
	_, err = view.SessionVersion(t.Context(), s, "view")
	require.ErrorIs(t, err, view.ErrNoCommonVersion, "the initiator found no common version")

	// An oversized list is refused before it is decoded, and creates no session.
	msg := &view.Message{SessionID: "big", Versions: make([]byte, preamble.MaxVersionsSize+1), Ctx: t.Context()}
	_, err = p.NewResponderSession("big", "ctx", "addr", []byte("peer"), view.Identity("caller"), msg)
	require.ErrorContains(t, err, "exceed")
}
