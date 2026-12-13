/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	gwebsocket "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// rawPeer drives one side of a multiplexed connection frame by frame, so a test can send
// frames the real peer never produces. Incoming frames land on frames; sync blocks until the
// other side has processed every frame written before it.
type rawPeer struct {
	t      *testing.T
	conn   *gwebsocket.Conn
	frames chan MultiplexedMessage
	pongs  chan struct{}
	done   chan struct{}
}

func newRawPeer(t *testing.T, conn *gwebsocket.Conn) *rawPeer {
	t.Helper()
	r := &rawPeer{
		t:      t,
		conn:   conn,
		frames: make(chan MultiplexedMessage, 1000),
		pongs:  make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	conn.SetPongHandler(func(string) error {
		r.pongs <- struct{}{}
		return nil
	})
	go func() {
		defer close(r.done)
		for {
			var mm MultiplexedMessage
			if err := conn.ReadJSON(&mm); err != nil {
				return
			}
			r.frames <- mm
		}
	}()
	t.Cleanup(func() { _ = conn.Close() })
	return r
}

// dialRaw opens a raw websocket to a MultiplexedProvider server.
func dialRaw(t *testing.T, srvURL string, cfg *tls.Config) *rawPeer {
	t.Helper()
	dialer := gwebsocket.Dialer{TLSClientConfig: cfg}
	conn, resp, err := dialer.Dial("wss://"+strings.TrimPrefix(srvURL, "https://")+"/p2p", nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return newRawPeer(t, conn)
}

func (r *rawPeer) send(mm MultiplexedMessage) {
	r.t.Helper()
	require.NoError(r.t, r.conn.WriteJSON(mm))
}

func (r *rawPeer) sendMeta(id SubConnId, peerID driver.PeerID) {
	r.t.Helper()
	r.send(MultiplexedMessage{ID: id, Msg: mustMarshal(StreamMeta{SessionID: "s" + id, PeerID: peerID})})
}

// sync relies on the other side's reader answering a ping only after it has handled every
// frame that precedes it on the wire.
func (r *rawPeer) sync() {
	r.t.Helper()
	require.NoError(r.t, r.conn.WriteControl(gwebsocket.PingMessage, nil, time.Now().Add(time.Second)))
	select {
	case <-r.pongs:
	case <-r.done:
		r.t.Fatal("connection closed while waiting for pong")
	case <-time.After(5 * time.Second):
		r.t.Fatal("timeout waiting for pong")
	}
}

// startMultiplexedServer starts a MultiplexedProvider server whose accepted streams are
// published on the returned channel, and returns the client TLS config and peer ID to dial it.
func startMultiplexedServer(t *testing.T, maxSubConns int) (url string, streams chan driver.P2PStream, clientTLS *tls.Config, clientID driver.PeerID) {
	t.Helper()
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, maxSubConns)
	// below the 5 s a rawPeer waits for a pong, which a stalled read loop answers late
	p.stallTimeout = time.Second
	t.Cleanup(func() { _ = p.Close() })
	serverTLS, clientTLS, clientID := testMutualTLSConfigs(t, false)
	streams = make(chan driver.P2PStream, 10)
	srv := startTestServer(t, p, serverTLS, func(s driver.P2PStream) { streams <- s })
	t.Cleanup(srv.Close)
	return srv.URL, streams, clientTLS, clientID
}

// next returns the next frame the other side sent.
func (r *rawPeer) next() MultiplexedMessage {
	r.t.Helper()
	select {
	case mm := <-r.frames:
		return mm
	case <-time.After(5 * time.Second):
		r.t.Fatal("timeout waiting for frame")
		return MultiplexedMessage{}
	}
}

// fillUntilClosed writes data frames for id until the other side answers with the EOF frame
// that closes it. Frames are sent one at a time with a sync in between, so no data frame for
// id is in flight once the sub-connection is closed.
func (r *rawPeer) fillUntilClosed(id SubConnId) {
	r.t.Helper()
	// receiverChan, the stream's reads channel and the value readMessages holds in hand; the
	// next frame waits stallTimeout for room and closes the sub-connection
	for range 2*100 + 2 {
		r.send(MultiplexedMessage{ID: id, Msg: []byte("x")})
		r.sync()
		select {
		case mm := <-r.frames:
			require.Equal(r.t, MultiplexedMessage{ID: id, Err: "EOF"}, mm)
			return
		default:
		}
	}
	r.t.Fatal("sub-connection was never closed")
}

func serverParent(t *testing.T, s driver.P2PStream) *multiplexedBaseConn {
	t.Helper()
	return s.(*stream).conn.(*subConnWithSpan).parentConn
}

func hasSubConn(c *multiplexedBaseConn, id SubConnId) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.subConns[id]
	return ok
}

func closingCount(c *multiplexedBaseConn) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.closing)
}

func receiveStream(t *testing.T, streams <-chan driver.P2PStream) driver.P2PStream {
	t.Helper()
	select {
	case s := <-streams:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for server stream")
		return nil
	}
}

// The server-side cap protects a node from a peer that bypasses the client-side check.
func TestServerRejectsSubConnsBeyondMax(t *testing.T) {
	t.Parallel()

	testSetup(t)
	url, streams, clientTLS, clientID := startMultiplexedServer(t, 1)
	raw := dialRaw(t, url, clientTLS)

	raw.sendMeta("1", clientID)
	s1 := receiveStream(t, streams)
	raw.sendMeta("2", clientID)
	require.Equal(t, MultiplexedMessage{ID: "2", Err: "max sub-connections reached"}, raw.next())

	// a second meta for a live sub-connection is data for it, not a new stream
	raw.sendMeta("1", clientID)
	raw.sync()
	require.Empty(t, streams)

	// Data the client sent on the rejected sub-connection before seeing the rejection is
	// dropped, even once a slot is free again.
	raw.send(MultiplexedMessage{ID: "1", Err: "EOF"})
	require.Equal(t, MultiplexedMessage{ID: "1", Err: "EOF"}, raw.next())
	raw.send(MultiplexedMessage{ID: "2", Msg: []byte("late")})
	raw.sync()
	raw.send(MultiplexedMessage{ID: "2", Err: "EOF"})
	raw.sync()
	require.Equal(t, 0, closingCount(serverParent(t, s1)))
}

// Closing a sub-connection must not turn the frames the client already sent on it into a
// new sub-connection: their payload is not a StreamMeta, so the server would take them for a
// peer ID mismatch and kill every sub-connection on the physical connection.
func TestServerDropsLateFramesForClosedSubConn(t *testing.T) {
	t.Parallel()

	testSetup(t)
	url, streams, clientTLS, clientID := startMultiplexedServer(t, 0)
	raw := dialRaw(t, url, clientTLS)

	raw.sendMeta("1", clientID)
	s1 := receiveStream(t, streams)
	raw.sendMeta("2", clientID)
	s2 := receiveStream(t, streams)
	parent := serverParent(t, s2)

	require.NoError(t, s1.Close())
	require.Equal(t, MultiplexedMessage{ID: "1", Err: "EOF"}, raw.next())
	raw.send(MultiplexedMessage{ID: "1", Msg: []byte("late")})
	raw.sync()
	require.True(t, hasSubConn(parent, "2"))
	require.Equal(t, 1, closingCount(parent))

	// the client's own Err frame acknowledges the close
	raw.send(MultiplexedMessage{ID: "1", Err: "EOF"})
	raw.sync()
	require.Equal(t, 0, closingCount(parent))

	// a close the client starts is acknowledged, not left waiting for an answer
	raw.send(MultiplexedMessage{ID: "2", Err: "EOF"})
	require.Equal(t, MultiplexedMessage{ID: "2", Err: "EOF"}, raw.next())
	raw.sync()
	require.False(t, hasSubConn(parent, "2"))
	require.Equal(t, 0, closingCount(parent))
}

func TestServerClosesSlowSubConn(t *testing.T) {
	t.Parallel()

	testSetup(t)
	url, streams, clientTLS, clientID := startMultiplexedServer(t, 0)
	raw := dialRaw(t, url, clientTLS)

	raw.sendMeta("1", clientID)
	slow := receiveStream(t, streams)
	raw.fillUntilClosed("1")
	require.False(t, hasSubConn(serverParent(t, slow), "1"))
	// a sender does not stop the moment the receiver falls behind
	raw.send(MultiplexedMessage{ID: "1", Msg: []byte("x")})
	raw.sync()

	// the physical connection still serves new sub-connections
	raw.sendMeta("2", clientID)
	s2 := receiveStream(t, streams)
	require.True(t, hasSubConn(serverParent(t, s2), "2"))
}

// A reader that falls behind but keeps reading, such as one starved of CPU during a burst,
// gets every frame: the sub-connection is closed only when its reader stalls.
func TestServerKeepsLaggingSubConn(t *testing.T) {
	t.Parallel()

	testSetup(t)
	url, streams, clientTLS, clientID := startMultiplexedServer(t, 0)
	raw := dialRaw(t, url, clientTLS)

	raw.sendMeta("1", clientID)
	lagging := receiveStream(t, streams)
	sc := lagging.(*stream).conn.(*subConnWithSpan).subConn
	const num = 300
	for range num {
		raw.send(MultiplexedMessage{ID: "1", Msg: []byte("x")})
	}
	// The stream's reads channel and the sub-connection's buffer are full: the reader is
	// behind by more than both hold.
	require.Eventually(t, func() bool { return len(sc.receiverChan) == cap(sc.receiverChan) }, 5*time.Second, time.Millisecond)

	got := 0
	buf := make([]byte, num)
	for got < num {
		n, err := lagging.Read(buf[got:])
		require.NoError(t, err, "read %d of %d bytes", got, num)
		got += n
	}
	require.Empty(t, raw.frames, "the server closed the sub-connection")
}

func TestServerIgnoresErrorFrameForUnknownSubConn(t *testing.T) {
	t.Parallel()

	testSetup(t)
	url, streams, clientTLS, clientID := startMultiplexedServer(t, 0)
	raw := dialRaw(t, url, clientTLS)

	raw.send(MultiplexedMessage{ID: "999", Err: "x"})
	raw.sendMeta("1", clientID)
	receiveStream(t, streams)
}

// startRawServer accepts one plain websocket connection and hands it to the test, so the test
// can play the server side of a MultiplexedProvider client frame by frame.
func startRawServer(t *testing.T) (addr string, peers <-chan *rawPeer) {
	t.Helper()
	ch := make(chan *rawPeer, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&gwebsocket.Upgrader{}).Upgrade(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		ch <- newRawPeer(t, conn)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://"), ch
}

func TestClientSubConnEdgeCases(t *testing.T) {
	t.Parallel()

	testSetup(t)
	addr, peers := startRawServer(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	p.stallTimeout = time.Second // see startMultiplexedServer
	t.Cleanup(func() { _ = p.Close() })
	info := driver.StreamInfo{RemotePeerID: "server", RemotePeerAddress: addr, SessionID: "s1"}

	// a stream nobody reads from
	_, err := p.NewClientStream(t.Context(), info, "client", nil)
	require.NoError(t, err)
	raw := <-peers
	require.Equal(t, "1", raw.next().ID)
	conn := firstClientConn(p)
	require.Equal(t, 1, subConnCount(conn))

	// Frames for an unknown ID, with or without an error, are dropped.
	raw.send(MultiplexedMessage{ID: "999", Err: "x"})
	raw.send(MultiplexedMessage{ID: "999", Msg: []byte("x")})
	raw.sync()
	require.Equal(t, 1, subConnCount(conn))

	raw.fillUntilClosed("1")
	require.Equal(t, 0, subConnCount(conn))
	require.Equal(t, 1, closingCount(conn.multiplexedBaseConn))
	raw.send(MultiplexedMessage{ID: "1", Err: "EOF"})
	raw.sync()
	require.Equal(t, 0, closingCount(conn.multiplexedBaseConn))

	// the physical connection still serves new sub-connections
	info.SessionID = "s2"
	_, err = p.NewClientStream(t.Context(), info, "client", nil)
	require.NoError(t, err)
	require.Equal(t, "2", raw.next().ID)
	require.Same(t, conn, firstClientConn(p))
}

func TestMultiplexedProviderClose(t *testing.T) {
	t.Parallel()

	testSetup(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	serverTLS, clientTLS, clientID := testMutualTLSConfigs(t, false)
	srv := startTestServer(t, NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0), serverTLS, func(driver.P2PStream) {})
	t.Cleanup(srv.Close)
	info := driver.StreamInfo{RemotePeerID: serverPeerID(t, serverTLS), RemotePeerAddress: strings.TrimPrefix(srv.URL, "https://"), SessionID: "s1"}

	// Concurrent stream creation and Close exercise the provider and connection locks.
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			info := info
			info.SessionID = fmt.Sprintf("s%d", i)
			_, _ = p.NewClientStream(t.Context(), info, clientID, clientTLS)
		})
	}
	st, err := p.NewClientStream(t.Context(), info, clientID, clientTLS)
	require.NoError(t, err)
	conn := firstClientConn(p)
	require.NotNil(t, conn)
	// Concurrent streams on the shared websocket draw sub-connection IDs from one counter
	// before registering them, so this stream's ID is not known in advance.
	sc, ok := st.(*stream).conn.(*subConn)
	require.True(t, ok)
	require.Same(t, conn.multiplexedBaseConn, sc.parentConn)

	require.NoError(t, p.Close())
	require.NoError(t, p.Close())
	wg.Wait()

	require.ErrorIs(t, sc.WriteMessage(gwebsocket.BinaryMessage, []byte("x")), gwebsocket.ErrCloseSent)
	require.False(t, sc.deliver(result{value: []byte("x")}))
	_, _, err = sc.ReadMessage()
	require.True(t, gwebsocket.IsCloseError(err, gwebsocket.CloseAbnormalClosure), "got %v", err)
	requirePhysicalConnClosed(t, conn)

	// Connections dialed concurrently with Close are killed rather than cached.
	p.mu.RLock()
	require.Empty(t, p.clients)
	p.mu.RUnlock()
	_, err = p.NewClientStream(t.Context(), info, clientID, clientTLS)
	require.ErrorContains(t, err, "provider is closed")
}

// http.Server.Shutdown neither closes nor waits for hijacked connections, so the provider
// must end the websockets it accepted itself.
func TestMultiplexedProviderCloseKillsServerConns(t *testing.T) { //nolint:paralleltest // goleak checks every goroutine in the process
	testSetup(t)
	ignore := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, ignore) })
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	serverTLS, clientTLS, clientID := testMutualTLSConfigs(t, false)
	streams := make(chan driver.P2PStream, 10)
	onStream := func(s driver.P2PStream) { streams <- s }
	errs := make(chan error, 10)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		errs <- p.NewServerStream(w, r, onStream) //nolint:contextcheck // server streams outlive the upgrade request by design
	}))
	srv.TLS = serverTLS
	srv.StartTLS()
	t.Cleanup(srv.Close)

	// A websocket the peer closes leaves the provider.
	gone := dialRaw(t, srv.URL, clientTLS)
	require.NoError(t, <-errs)
	require.NoError(t, gone.conn.Close())
	require.Eventually(t, func() bool { return serverConnCount(p) == 0 }, 5*time.Second, 10*time.Millisecond)

	raw := dialRaw(t, srv.URL, clientTLS)
	require.NoError(t, <-errs)
	raw.sendMeta("1", clientID)
	s := receiveStream(t, streams)

	require.NoError(t, p.Close())
	requireClosed(t, raw)
	_, err := s.Read(make([]byte, 1))
	require.Error(t, err)

	// Websockets upgraded after Close are closed at once.
	late := dialRaw(t, srv.URL, clientTLS)
	require.ErrorContains(t, <-errs, "provider is closed")
	requireClosed(t, late)
}

func requireClosed(t *testing.T, r *rawPeer) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		t.Fatal("server websocket still open after Close")
	}
}

// When both ends of a websocket belong to the provider, or the peer goes away during Close,
// closing a socket fails although it is closed. Close must not report that as an error.
func TestMultiplexedProviderCloseAfterPeerReset(t *testing.T) {
	t.Parallel()

	testSetup(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	serverTLS, clientTLS, clientID := testMutualTLSConfigs(t, false)
	streams := make(chan driver.P2PStream, 1)
	srv := startTestServer(t, p, serverTLS, func(s driver.P2PStream) { streams <- s })
	t.Cleanup(srv.Close)
	info := driver.StreamInfo{RemotePeerID: serverPeerID(t, serverTLS), RemotePeerAddress: strings.TrimPrefix(srv.URL, "https://"), SessionID: "s1"}
	_, err := p.NewClientStream(t.Context(), info, clientID, clientTLS)
	require.NoError(t, err)
	receiveStream(t, streams)

	// Reset the client's TCP connection, so the server's TLS close alert fails.
	tcp, ok := firstClientConn(p).conn.NetConn().(*tls.Conn).NetConn().(*net.TCPConn)
	require.True(t, ok)
	require.NoError(t, tcp.SetLinger(0))
	require.NoError(t, tcp.Close())

	require.NoError(t, p.Close())
}

func serverConnCount(p *MultiplexedProvider) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.servers)
}

func TestMultiplexedProviderStreamErrors(t *testing.T) {
	t.Parallel()

	testSetup(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() { _ = p.Close() })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())

	_, err = p.NewClientStream(t.Context(), driver.StreamInfo{RemotePeerAddress: addr}, "client", &tls.Config{MinVersion: tls.VersionTLS13})
	require.ErrorContains(t, err, "failed to open websocket")
	p.mu.RLock()
	require.Empty(t, p.clients)
	p.mu.RUnlock()

	requireServerStreamErrors(t, p)
}

// requireServerStreamErrors checks that NewServerStream rejects a request without TLS state
// and a TLS request that is not a websocket upgrade.
func requireServerStreamErrors(t *testing.T, p websocket.StreamProvider) {
	t.Helper()
	noCallback := func(driver.P2PStream) { t.Error("unexpected stream") }

	err := p.NewServerStream(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/p2p", nil), noCallback)
	require.ErrorContains(t, err, "failed extracting expected peerID")

	_, clientTLS, _ := testMutualTLSConfigs(t, false)
	cert, err := x509.ParseCertificate(clientTLS.Certificates[0].Certificate[0])
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "/p2p", nil)
	req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	err = p.NewServerStream(httptest.NewRecorder(), req, noCallback)
	require.ErrorContains(t, err, "failed to open websocket")
}

// pipeHijacker is an http.ResponseWriter whose Hijack returns one end of a net.Pipe, so
// gorilla/websocket's server-side Upgrade runs without a TCP socket. net.Pipe is unbuffered:
// a Write blocks until the other end reads it, which makes a stuck write deterministic.
type pipeHijacker struct {
	conn net.Conn
	br   *bufio.Reader
}

func (*pipeHijacker) Header() http.Header         { return http.Header{} }
func (*pipeHijacker) Write(p []byte) (int, error) { return len(p), nil }
func (*pipeHijacker) WriteHeader(int)             {}
func (h *pipeHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return h.conn, bufio.NewReadWriter(h.br, bufio.NewWriter(h.conn)), nil
}

// newPipedWebsocketPair upgrades a net.Pipe to a websocket and returns both ends: serverConn
// is the hijacked server side of the upgrade, clientConn the dialer side.
func newPipedWebsocketPair(t *testing.T) (serverConn, clientConn *gwebsocket.Conn) {
	t.Helper()

	serverSide, clientSide := net.Pipe()
	// Unblocks the upgrade goroutine if the helper fails before handing the conns over.
	t.Cleanup(func() {
		_ = serverSide.Close()
		_ = clientSide.Close()
	})

	serverWSCh := make(chan *gwebsocket.Conn, 1)
	serverErrCh := make(chan error, 1)
	go func() {
		br := bufio.NewReader(serverSide)
		req, err := http.ReadRequest(br)
		if err != nil {
			serverErrCh <- err
			return
		}
		conn, err := (&gwebsocket.Upgrader{}).Upgrade(&pipeHijacker{conn: serverSide, br: br}, req, nil)
		if err != nil {
			serverErrCh <- err
			return
		}
		serverWSCh <- conn
	}()

	// pipeHijacker drops the HTTP error a failed Upgrade writes, so bound the handshake.
	dialer := gwebsocket.Dialer{
		NetDialContext: func(context.Context, string, string) (net.Conn, error) {
			return clientSide, nil
		},
		HandshakeTimeout: 2 * time.Second,
	}
	clientWSConn, resp, err := dialer.Dial("ws://pipe/", nil)
	require.NoError(t, err)
	_ = resp.Body.Close()

	var serverWSConn *gwebsocket.Conn
	select {
	case serverWSConn = <-serverWSCh:
	case err := <-serverErrCh:
		t.Fatalf("server-side websocket upgrade failed: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server-side websocket upgrade")
	}

	return serverWSConn, clientWSConn
}

// newPipedServerConn runs a multiplexedServerConn on one end of a net.Pipe and returns the
// raw websocket on the other end, so the test acts as the peer and decides when to read.
func newPipedServerConn(t *testing.T, expectedPeerID driver.PeerID, maxSubConns int, cb func(driver.P2PStream)) (*multiplexedServerConn, *gwebsocket.Conn) {
	t.Helper()
	serverWSConn, clientWSConn := newPipedWebsocketPair(t)
	sc := newServerConn(serverWSConn, expectedPeerID, noop.NewTracerProvider().Tracer("test"), newMetrics(&disabled.Provider{}), maxSubConns, 0, stallTimeout, Keepalive{}, cb, func() {})
	return sc, clientWSConn
}

// newPipedClientConn runs a multiplexedClientConn on one end of a net.Pipe and returns the
// raw websocket on the other end, so the test acts as the peer and decides when to read.
func newPipedClientConn(t *testing.T, maxSubConns int, onClose func()) (*multiplexedClientConn, *gwebsocket.Conn) {
	t.Helper()
	serverWSConn, clientWSConn := newPipedWebsocketPair(t)
	cc := newClientConn(clientWSConn, noop.NewTracerProvider().Tracer("test"), newMetrics(&disabled.Provider{}), maxSubConns, 0, stallTimeout, Keepalive{}, onClose)
	return cc, serverWSConn
}

// TestNewServerSubConn_RejectionWriteDoesNotHoldMapLock checks that newServerSubConn releases
// the sub-connection map lock (mu) before writing a rejection frame. The peer does not read,
// so the write blocks on the pipe while holding writeMu; mu must stay acquirable meanwhile.
func TestNewServerSubConn_RejectionWriteDoesNotHoldMapLock(t *testing.T) { //nolint:paralleltest // goleak checks every goroutine in the process
	testSetup(t)

	const peerID driver.PeerID = "legit-peer"

	tests := []struct {
		name        string
		maxSubConns int
		claimedPeer driver.PeerID
		wantErr     string
	}{
		// The established sub-connection fills the cap, so ID 2 is rejected.
		{name: "max sub-connections", maxSubConns: 1, claimedPeer: peerID, wantErr: "max sub-connections reached"},
		{name: "peer identity binding", maxSubConns: 2, claimedPeer: "spoofed-peer", wantErr: "peer identity binding failed"},
	}
	for _, tt := range tests { //nolint:paralleltest // goleak snapshots need serial subtests
		t.Run(tt.name, func(t *testing.T) { //nolint:paralleltest // goleak snapshots need serial subtests
			ignore := goleak.IgnoreCurrent()
			t.Cleanup(func() { goleak.VerifyNone(t, ignore) })

			streams := make(chan driver.P2PStream, 1)
			sc, peer := newPipedServerConn(t, peerID, tt.maxSubConns, func(s driver.P2PStream) { streams <- s })
			t.Cleanup(func() { _ = peer.Close() })

			require.NoError(t, peer.WriteJSON(MultiplexedMessage{ID: "1", Msg: mustMarshal(StreamMeta{PeerID: peerID})}))
			select {
			case <-streams:
			case <-time.After(2 * time.Second):
				t.Fatal("server never accepted the first sub-connection")
			}

			require.NoError(t, peer.WriteJSON(MultiplexedMessage{ID: "2", Msg: mustMarshal(StreamMeta{PeerID: tt.claimedPeer})}))

			// The read loop is now stuck writing the rejection frame to a peer that does not read.
			require.Eventually(t, func() bool {
				if sc.writeMu.TryLock() {
					sc.writeMu.Unlock()
					return false
				}
				return true
			}, 2*time.Second, 5*time.Millisecond, "rejection write never blocked")

			require.True(t, sc.mu.TryLock(), "mu is held across the blocked rejection write")
			sc.mu.Unlock()

			var rejection MultiplexedMessage
			require.NoError(t, peer.ReadJSON(&rejection))
			require.Equal(t, "2", rejection.ID)
			require.Equal(t, tt.wantErr, rejection.Err)
		})
	}
}

// TestFailedWriteKillsConnection_Server verifies that when a write on a server multiplexed
// connection fails (e.g. write deadline times out on an unresponsive peer), the connection
// is killed, sub-connections are shut down, and the read loop exits.
func TestFailedWriteKillsConnection_Server(t *testing.T) { //nolint:paralleltest // goleak checks every goroutine in the process
	testSetup(t)
	ignore := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, ignore) })

	const peerID driver.PeerID = "legit-peer"
	streams := make(chan driver.P2PStream, 1)
	sc, peer := newPipedServerConn(t, peerID, 1, func(s driver.P2PStream) { streams <- s })
	t.Cleanup(func() { _ = peer.Close() })

	sc.writeTimeout = 50 * time.Millisecond

	// Open the first sub-connection, filling maxSubConns=1.
	require.NoError(t, peer.WriteJSON(MultiplexedMessage{ID: "1", Msg: mustMarshal(StreamMeta{PeerID: peerID})}))
	var s driver.P2PStream
	select {
	case s = <-streams:
	case <-time.After(2 * time.Second):
		t.Fatal("server never accepted the first sub-connection")
	}

	sc.mu.RLock()
	require.Len(t, sc.subConns, 1, "first sub-connection should be registered")
	sc.mu.RUnlock()

	// Trigger a rejection write by attempting to open a second sub-connection.
	require.NoError(t, peer.WriteJSON(MultiplexedMessage{ID: "2", Msg: mustMarshal(StreamMeta{PeerID: peerID})}))

	// Peer intentionally does not read the rejection frame.
	// The server's write will block on the unbuffered pipe until sc.writeTimeout expires.
	// Kill sets closed before it clears subConns, so wait for both.
	require.Eventually(t, func() bool {
		sc.mu.RLock()
		defer sc.mu.RUnlock()
		return sc.closed.Load() && len(sc.subConns) == 0
	}, 2*time.Second, 10*time.Millisecond, "server connection was not killed after write timeout")

	// Verify the established sub-connection stream was shut down.
	buf := make([]byte, 10)
	_, err := s.Read(buf)
	require.Error(t, err, "reading from shut-down stream should return an error")
}

// TestFailedWriteKillsConnection_Client verifies that when a write on a client multiplexed
// connection fails (e.g. write deadline times out on an unresponsive peer), the connection
// is killed, sub-connections are shut down, and the onClose hook evicts it.
func TestFailedWriteKillsConnection_Client(t *testing.T) { //nolint:paralleltest // goleak checks every goroutine in the process
	testSetup(t)
	ignore := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, ignore) })

	closedCalled := make(chan struct{})
	cc, peer := newPipedClientConn(t, 10, func() { close(closedCalled) })
	t.Cleanup(func() { _ = peer.Close() })

	cc.writeTimeout = 50 * time.Millisecond

	// Open a sub-connection. newClientSubConn writes the initial meta frame.
	streamCh := make(chan driver.P2PStream, 1)
	errCh := make(chan error, 1)
	go func() {
		s, err := cc.newClientSubConn(t.Context(), "client-peer", driver.StreamInfo{
			RemotePeerID:      "server-peer",
			RemotePeerAddress: "pipe",
			ContextID:         "c1",
			SessionID:         "s1",
		})
		if err != nil {
			errCh <- err
			return
		}
		streamCh <- s
	}()

	// Peer reads the meta frame to complete sub-connection establishment.
	var meta MultiplexedMessage
	require.NoError(t, peer.ReadJSON(&meta))

	var s driver.P2PStream
	select {
	case s = <-streamCh:
	case err := <-errCh:
		t.Fatalf("newClientSubConn failed: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for newClientSubConn")
	}

	cc.mu.RLock()
	require.Len(t, cc.subConns, 1, "sub-connection should be registered")
	cc.mu.RUnlock()

	// Peer now stops reading, so the write fails once cc.writeTimeout expires.
	require.Error(t, sendMsg(s, []byte("payload")), "write on unresponsive pipe should fail")

	// Kill sets closed before it clears subConns, so wait for both.
	require.Eventually(t, func() bool {
		cc.mu.RLock()
		defer cc.mu.RUnlock()
		return cc.closed.Load() && len(cc.subConns) == 0
	}, 2*time.Second, 10*time.Millisecond, "client connection was not killed after write timeout")

	// Verify onClose callback was invoked (which evicts connection from provider cache).
	select {
	case <-closedCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("onClose callback was not invoked")
	}

	// Verify reading from stream returns error.
	buf := make([]byte, 10)
	_, err := s.Read(buf)
	require.Error(t, err, "reading from shut-down client stream should return an error")
}

// TestNewClientStream_HangingPeerDoesNotBlockHealthyPeer checks that an unresponsive peer
// that accepts TCP connections but hangs during the WebSocket handshake does not block stream
// creation to healthy peers, and does not hold the provider lock while dialing (Issue #1975).
func TestNewClientStream_HangingPeerDoesNotBlockHealthyPeer(t *testing.T) {
	t.Parallel()

	testSetup(t)

	hang, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = hang.Close() }()

	go func() {
		for {
			c, err := hang.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
		}
	}()

	healthy, _ := startRawServer(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() { _ = p.Close() })

	hangErrCh := make(chan error, 1)
	go func() {
		_, err := p.NewClientStream(t.Context(), driver.StreamInfo{RemotePeerAddress: hang.Addr().String()}, "client", nil)
		hangErrCh <- err
	}()

	// Allow the hanging dial to begin and hold the in-flight dial entry for hang.
	time.Sleep(100 * time.Millisecond)

	// Verify the provider lock is NOT held while the dial is blocked on the hanging peer.
	require.True(t, p.mu.TryLock(), "provider lock p.mu is held while dial is hanging")
	p.mu.Unlock()

	// Stream creation to the healthy peer must succeed promptly and not be blocked by the hanging dial.
	healthyDone := make(chan error, 1)
	go func() {
		_, err := p.NewClientStream(t.Context(), driver.StreamInfo{RemotePeerAddress: healthy}, "client", nil)
		healthyDone <- err
	}()

	select {
	case err := <-healthyDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("healthy peer stream creation was blocked by hanging peer dial")
	}
}

// TestNewClientStream_ConcurrentDialsShareConnection checks that concurrent callers attempting
// to open a stream to the same address share a single physical websocket connection (Issue #1975).
func TestNewClientStream_ConcurrentDialsShareConnection(t *testing.T) {
	t.Parallel()

	testSetup(t)

	addr, peers := startRawServer(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() { _ = p.Close() })

	const concurrentCallers = 10
	var wg sync.WaitGroup
	errCh := make(chan error, concurrentCallers)

	for i := range concurrentCallers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			info := driver.StreamInfo{
				RemotePeerAddress: addr,
				RemotePeerID:      "server",
				SessionID:         fmt.Sprintf("session-%d", id),
			}
			_, err := p.NewClientStream(t.Context(), info, "client", nil)
			if err != nil {
				errCh <- err
			}
		}(i)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}

	// Exactly one physical client connection should have been established to the server.
	// Block for the first: a dial returns once the upgrade response is written, before the
	// server handler hands the connection to peers.
	select {
	case <-peers:
	case <-time.After(10 * time.Second):
		t.Fatal("expected at least one server connection")
	}

	select {
	case <-peers:
		t.Fatal("expected only one physical connection to be dialed, but received multiple")
	default:
		// Expected: no duplicate connection
	}
}

// TestNewClientStream_StaleOnCloseDoesNotEvictReconnectedClient verifies that an asynchronous
// onClose callback from an earlier connection does not evict a newly registered connection
// under the same URL (e.g. after a reconnect).
func TestNewClientStream_StaleOnCloseDoesNotEvictReconnectedClient(t *testing.T) {
	t.Parallel()

	testSetup(t)

	addr, _ := startRawServer(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() { _ = p.Close() })

	key := clientKey{url: fmt.Sprintf("ws://%s/p2p", addr)}
	info := driver.StreamInfo{RemotePeerAddress: addr}

	// First dial establishes connA in p.clients.
	s1, err := p.NewClientStream(t.Context(), info, "client", nil)
	require.NoError(t, err)
	_ = s1.Close()

	p.mu.RLock()
	connA := p.clients[key]
	p.mu.RUnlock()
	require.NotNil(t, connA)

	// Kill connA so its readIncoming exits and queues its onClose callback.
	require.NoError(t, connA.Kill())

	// Register connB under the same URL before connA's onClose finishes.
	rawWS, resp, err := (&gwebsocket.Dialer{}).Dial("ws://"+addr+"/p2p", nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	connB := newClientConn(rawWS, p.tracer, p.m, 0, 0, stallTimeout, Keepalive{}, func() {})

	p.mu.Lock()
	p.clients[key] = connB
	p.mu.Unlock()

	// Wait a moment for connA's onClose callback goroutine to execute.
	time.Sleep(100 * time.Millisecond)

	// Verify that connB was NOT evicted by connA's onClose.
	p.mu.RLock()
	currentConn := p.clients[key]
	p.mu.RUnlock()
	require.Equal(t, connB, currentConn, "stale onClose callback evicted reconnected client connB")
}

// TestNewClientStream_ImmediateServerCloseIsNotCached dials a server that drops the websocket
// immediately. onClose must not read the client connection before getClientConn has assigned
// and cached it, and the closed connection must not stay in the cache.
func TestNewClientStream_ImmediateServerCloseIsNotCached(t *testing.T) { //nolint:paralleltest,tparallel
	up := gwebsocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err == nil {
			_ = c.Close()
		}
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	for range 20 {
		p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
		_, _ = p.NewClientStream(t.Context(), driver.StreamInfo{RemotePeerAddress: addr}, "client", nil)
		require.Eventually(t, func() bool {
			p.mu.RLock()
			defer p.mu.RUnlock()
			return len(p.clients) == 0
		}, time.Second, time.Millisecond, "a closed client connection is still cached")
		_ = p.Close()
	}
}

// TestNewClientStream_PostShutdownDialsRefused verifies that NewClientStream returns an error
// and refuses to dial or register new connections after the provider has been shut down via KillAll.
func TestNewClientStream_PostShutdownDialsRefused(t *testing.T) {
	t.Parallel()

	testSetup(t)

	addr, _ := startRawServer(t)
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)

	require.NoError(t, p.KillAll())

	info := driver.StreamInfo{RemotePeerAddress: addr}
	_, err := p.NewClientStream(t.Context(), info, "client", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "provider is closed")

	p.mu.RLock()
	defer p.mu.RUnlock()
	require.Empty(t, p.clients)
	require.Empty(t, p.dialing)
}

// TestNewClientStream_KillAllDuringInFlightDial verifies that if KillAll is invoked while a dial
// is in-flight, the completing dial detects that the provider was closed, terminates the freshly
// opened connection, returns "provider is closed", and does not insert it into p.clients.
func TestNewClientStream_KillAllDuringInFlightDial(t *testing.T) {
	t.Parallel()

	testSetup(t)

	dialing := make(chan struct{})
	allowUpgrade := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(dialing)
		<-allowUpgrade
		conn, err := (&gwebsocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
		}
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)

	errCh := make(chan error, 1)
	go func() {
		info := driver.StreamInfo{RemotePeerAddress: addr}
		_, err := p.NewClientStream(t.Context(), info, "client", nil)
		errCh <- err
	}()

	// Wait until client has reached the server and is in-flight dialing.
	select {
	case <-dialing:
	case <-time.After(2 * time.Second):
		t.Fatal("client dial never reached server")
	}

	// Now shut down the provider while the dial is in-flight.
	require.NoError(t, p.KillAll())

	// Allow the server to complete the WebSocket upgrade.
	close(allowUpgrade)

	select {
	case err := <-errCh:
		require.Error(t, err)
		require.Contains(t, err.Error(), "provider is closed")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight dial to return")
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	require.Empty(t, p.clients, "fresh connection leaked into p.clients after KillAll")
}

// TestNewClientStream_DialHonoursCallerContextDeadline verifies that the dialer honours
// the caller context deadline and returns promptly rather than blocking for the full
// handshake timeout when connecting to an unresponsive peer.
func TestNewClientStream_DialHonoursCallerContextDeadline(t *testing.T) {
	t.Parallel()

	testSetup(t)

	hang, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = hang.Close() }()

	go func() {
		for {
			c, err := hang.Accept()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
		}
	}()

	p := NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
	t.Cleanup(func() { _ = p.Close() })

	// start is taken before the context, so the deadline cannot begin before the measurement.
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()

	_, err = p.NewClientStream(ctx, driver.StreamInfo{RemotePeerAddress: hang.Addr().String()}, "client", nil)
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.GreaterOrEqual(t, elapsed, 300*time.Millisecond)
	assert.Less(t, elapsed, 2*time.Second, "dial was not bounded by caller context deadline")
}

// When the peer closes a sub-connection, its reader gets the peer's error only once the
// sub-connection is closed, so the Close the reader then makes waits for no acknowledgement:
// the peer has already sent its Err frame, and none would come. Each closed sub-connection that
// waited would stay in closing until the connection dies. The race is narrow, so the test
// closes many sub-connections on one connection.
func TestSubConnClosedByPeerDoesNotAwaitAck(t *testing.T) {
	t.Parallel()
	testSetup(t)

	const n = 1000
	for _, side := range []string{"server", "client"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()
			var c *multiplexedBaseConn
			var peerWS *gwebsocket.Conn
			if side == "server" {
				sc, ws := newPipedServerConn(t, "client-peer", n, func(driver.P2PStream) {})
				c, peerWS = sc.multiplexedBaseConn, ws
			} else {
				cc, ws := newPipedClientConn(t, n, func() {})
				c, peerWS = cc.multiplexedBaseConn, ws
			}
			raw := newRawPeer(t, peerWS)

			// Each reader does what a stream does on an error: it closes the sub-connection.
			errs := make(chan error, n)
			for i := range n {
				id := fmt.Sprint(i)
				sc := c.newSubConn(id)
				c.mu.Lock()
				c.subConns[id] = sc
				c.mu.Unlock()
				go func() {
					_, _, err := sc.ReadMessage()
					errs <- errors.Join(err, sc.Close())
				}()
				raw.send(MultiplexedMessage{ID: id, Err: "EOF"})
			}
			for range n {
				require.ErrorIs(t, <-errs, io.EOF)
			}
			// Each ID is acknowledged once, by whichever goroutine shut it down.
			acks := make(map[SubConnId]struct{}, n)
			for range n {
				mm := raw.next()
				require.Equal(t, "EOF", mm.Err)
				acks[mm.ID] = struct{}{}
			}
			require.Len(t, acks, n)
			raw.sync()
			require.Empty(t, raw.frames, "a Close after the peer's close sends nothing")
			require.Equal(t, 0, closingCount(c))
		})
	}
}

// When both sides close a sub-connection at once, each side's Err frame is the other's
// acknowledgement, so neither side keeps the ID in closing. The local Close and the peer's Err
// frame race in two places: before the read loop looks the ID up, and between that lookup and
// the read loop's shutdown. The race is narrow, so the test closes many sub-connections.
func TestSubConnClosedByBothSidesAtOnce(t *testing.T) {
	t.Parallel()
	testSetup(t)

	const n = 1000
	for _, side := range []string{"server", "client"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()
			var c *multiplexedBaseConn
			var peerWS *gwebsocket.Conn
			if side == "server" {
				sc, ws := newPipedServerConn(t, "client-peer", n, func(driver.P2PStream) {})
				c, peerWS = sc.multiplexedBaseConn, ws
			} else {
				cc, ws := newPipedClientConn(t, n, func() {})
				c, peerWS = cc.multiplexedBaseConn, ws
			}
			raw := newRawPeer(t, peerWS)

			errs := make(chan error, n)
			for i := range n {
				id := fmt.Sprint(i)
				sc := c.newSubConn(id)
				c.mu.Lock()
				c.subConns[id] = sc
				c.mu.Unlock()
				go func() { errs <- sc.Close() }()
				raw.send(MultiplexedMessage{ID: id, Err: "EOF"})
			}
			for range n {
				require.NoError(t, <-errs)
			}
			acks := make(map[SubConnId]struct{}, n)
			for range n {
				mm := raw.next()
				require.Equal(t, "EOF", mm.Err)
				acks[mm.ID] = struct{}{}
			}
			require.Len(t, acks, n)
			raw.sync()
			require.Empty(t, raw.frames, "each ID gets exactly one Err frame")
			require.Equal(t, 0, closingCount(c))
		})
	}
}

// A short keepalive caps the wait for a lagging reader, so the peer never times out the
// websocket while the read loop waits.
func TestKeepaliveCapsStall(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 5*time.Second, Keepalive{}.capStall(5*time.Second))
	assert.Equal(t, 5*time.Second, Keepalive{Interval: 30 * time.Second, Timeout: 10 * time.Second}.capStall(5*time.Second))
	assert.Equal(t, 500*time.Millisecond, Keepalive{Interval: time.Second, Timeout: time.Second}.capStall(5*time.Second))
	assert.Equal(t, 500*time.Millisecond, Keepalive{Interval: 30 * time.Second, Timeout: time.Second}.capStall(5*time.Second))
	assert.Equal(t, 5*time.Second, Keepalive{Interval: time.Second}.capStall(5*time.Second))
}
