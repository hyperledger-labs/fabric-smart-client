/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/web/client"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/web/server"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

const (
	contextIDLabel        tracing.LabelName = "context_id"
	defaultContextIDLabel string            = "context"
	readTimeout                             = 10 * time.Minute
	writeTimeout                            = 2 * time.Minute
	defaultMaxSubConns                      = 100
	DefaultStreamTimeout                    = 10 * time.Minute
	pingInterval                            = 30 * time.Second
	// stallTimeout is how long the read loop of a multiplexed websocket waits for a
	// sub-connection's reader to take a frame before it closes that sub-connection. The wait
	// holds up every sub-connection of the websocket and the answers to the peer's pings, so it
	// stays well below the default keepalive window.
	stallTimeout = 5 * time.Second
)

//nolint:revive // var-naming: renaming this exported type alias is an API break; see follow-up
type SubConnId = string

// MultiplexedMessage is one frame on a multiplexed websocket. The client opens a sub-connection
// by sending a frame for a new ID whose Msg is a JSON [StreamMeta]; later frames for that ID
// carry stream data. A frame with Err set closes the sub-connection; the side that closes first
// sends io.EOF, and the peer answers with its own Err frame for the same ID.
type MultiplexedMessage struct {
	ID  SubConnId `json:"id"`
	Msg []byte    `json:"msg"`
	Err string    `json:"err"`
}

// inFlightDial tracks an in-progress dial to a websocket URL so concurrent callers
// share the same connection without holding the provider lock during the network dial.
type inFlightDial struct {
	done chan struct{}
	conn *multiplexedClientConn
	err  error
}

// clientKey identifies a cached client connection. It includes the peer ID because the
// server certificate is checked against it only when the connection is dialed: a connection
// is reused only for streams to the peer it was verified for.
type clientKey struct {
	url    string
	peerID driver.PeerID
}

// MultiplexedProvider multiplexes streams over one websocket per remote URL and peer ID. It
// owns the websockets it dials and the ones it accepts in NewServerStream, and Close ends all
// of them.
type MultiplexedProvider struct {
	// mu protects clients, servers, dialing, and closed. It is never held across a network
	// dial, write, or close: a peer that never answers or stops reading blocks for up to the
	// handshake or write timeout, and stream creation to other peers must proceed.
	mu      sync.RWMutex
	clients map[clientKey]*multiplexedClientConn
	// retired holds the client websockets Retire took out of clients; they serve the streams
	// already open on them until they close.
	retired map[*multiplexedClientConn]struct{}
	servers map[*multiplexedServerConn]struct{}
	dialing map[clientKey]*inFlightDial
	closed  bool

	tracer      trace.Tracer
	m           *Metrics
	trackerDone chan struct{}
	killOnce    sync.Once
	// stallTimeout is the stallTimeout of the websockets the provider dials or accepts.
	stallTimeout time.Duration

	MaxSubConns int
	// MaxRecvMsgSize is the size of the largest payload a connection receives; <= 0 means the
	// default (10 MiB). It sizes the read limit of the physical connection so that a payload of
	// that size fits in its frame; the exact check of the payload size is the comm layer's.
	MaxRecvMsgSize int
	// MaxSendMsgSize caps the size of a single sent payload; <= 0 means the default (10 MiB).
	MaxSendMsgSize int
	// Keepalive makes every websocket this provider dials or accepts detect a peer that is
	// gone without closing the connection; see Keepalive. Set it before the first stream.
	Keepalive Keepalive
}

// Keepalive is the liveness check of a multiplexed websocket. Each side pings the other
// every Interval and closes the websocket, with all its sub-connections, when nothing,
// neither a pong nor a frame, arrives within Interval plus Timeout. A connection cut
// without a reset, such as by a network partition or a load balancer that drops an idle
// flow, is therefore closed within Interval plus Timeout. A zero Interval sends no pings,
// and the read deadline stays as it is without a keepalive.
type Keepalive struct {
	Interval time.Duration
	Timeout  time.Duration
}

// enabled reports whether k sends pings.
func (k Keepalive) enabled() bool { return k.Interval > 0 }

// capStall bounds the read loop's wait for a lagging reader to half of k.Timeout. The loop
// answers no ping while it waits, so the pong to a ping that arrives during the wait is late
// by up to the wait, and a peer with the same keepalive closes the websocket when the pong
// is more than Timeout late. A ping that arrives during several waits in a row can still
// miss that bound.
func (k Keepalive) capStall(stall time.Duration) time.Duration {
	if limit := k.Timeout / 2; k.enabled() && limit > 0 && limit < stall {
		return limit
	}
	return stall
}

// KillAll closes the provider and kills every websocket it dialed or accepted, together with
// their sub-connections. Once it starts, NewClientStream fails and NewServerStream rejects new
// websockets. KillAll always returns nil: a socket is closed even when closing it fails, which
// happens whenever the peer already went away, so such errors are only logged.
func (c *MultiplexedProvider) KillAll() error {
	c.killOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		close(c.trackerDone)
		conns := make([]*multiplexedBaseConn, 0, len(c.clients)+len(c.retired)+len(c.servers))
		for _, cl := range c.clients {
			conns = append(conns, cl.multiplexedBaseConn)
		}
		for cl := range c.retired {
			conns = append(conns, cl.multiplexedBaseConn)
		}
		for sc := range c.servers {
			conns = append(conns, sc.multiplexedBaseConn)
		}
		clear(c.clients)
		clear(c.retired)
		clear(c.servers)
		clear(c.dialing)
		c.mu.Unlock()

		// Killing closes each socket, which can block on the TLS close alert to a peer
		// that stopped reading, so it runs without mu.
		for _, conn := range conns {
			if err := conn.Kill(); err != nil {
				logger.Debugf("error closing websocket: %v", err)
			}
		}
	})

	return nil
}

// Close is KillAll.
func (c *MultiplexedProvider) Close() error {
	return c.KillAll()
}

func NewMultiplexedProvider(tracerProvider tracing.Provider, metricsProvider metrics.Provider, maxSubConns int) *MultiplexedProvider {
	if maxSubConns <= 0 {
		maxSubConns = defaultMaxSubConns
	}
	p := &MultiplexedProvider{
		clients: make(map[clientKey]*multiplexedClientConn),
		retired: make(map[*multiplexedClientConn]struct{}),
		servers: make(map[*multiplexedServerConn]struct{}),
		dialing: make(map[clientKey]*inFlightDial),
		tracer: tracerProvider.Tracer("multiplexed_ws", tracing.WithMetricsOpts(tracing.MetricsOpts{
			LabelNames: []tracing.LabelName{contextIDLabel},
		})),
		m:            newMetrics(metricsProvider),
		MaxSubConns:  maxSubConns,
		stallTimeout: stallTimeout,
	}

	// spawn ActiveSubConn tracker
	p.trackerDone = StartTracker(func() {
		sum := 0
		p.mu.RLock()
		for _, c := range p.clients {
			c.mu.RLock()
			sum += len(c.subConns)
			c.mu.RUnlock()
		}
		p.mu.RUnlock()
		p.m.ActiveSubConns.Set(float64(sum))
	})

	return p
}

func StartTracker(f func()) chan struct{} {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				f()
			case <-done:
				return
			}
		}
	}()
	return done
}

func (c *MultiplexedProvider) getClientConn(ctx context.Context, urlStr string, info driver.StreamInfo, src driver.PeerID, config *tls.Config) (*multiplexedClientConn, error) {
	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		return nil, errors.New("provider is closed")
	}
	key := clientKey{url: urlStr, peerID: info.RemotePeerID}
	conn, ok := c.clients[key]
	c.mu.RUnlock()
	// A killed connection stays cached until its onClose runs; dial a new one instead.
	if ok && !conn.closed.Load() {
		return conn, nil
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("provider is closed")
	}
	if conn, ok = c.clients[key]; ok && !conn.closed.Load() {
		c.mu.Unlock()
		return conn, nil
	}

	if inFlight, dialing := c.dialing[key]; dialing {
		c.mu.Unlock()
		select {
		case <-inFlight.done:
		case <-c.trackerDone:
			return nil, errors.New("provider is closed")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		c.mu.RLock()
		closed := c.closed
		c.mu.RUnlock()
		if closed {
			return nil, errors.New("provider is closed")
		}
		if inFlight.err != nil {
			return nil, inFlight.err
		}
		return inFlight.conn, nil
	}

	inFlight := &inFlightDial{done: make(chan struct{})}
	c.dialing[key] = inFlight
	c.mu.Unlock()

	wsConn, header, err := client.OpenWSClientConn(ctx, urlStr, verifyServer(config, info.RemotePeerID), wireReadLimit(c.MaxRecvMsgSize))
	var serverPre *preamblepb.Preamble
	if err == nil && config != nil {
		err = verifyServerPeerID(wsConn, info.RemotePeerID)
	}
	if err == nil {
		// Read only after the server's certificate is bound to the dialed peer ID.
		serverPre, err = serverPreamble(info.RemotePeerID, header)
	}
	if err != nil && wsConn != nil {
		_ = wsConn.Close()
	}
	if err != nil {
		logger.Errorf("Failed to open websocket connection from [%s] to [%s@%s]: %s", src, info.RemotePeerID, info.RemotePeerAddress, err.Error())
		dialErr := errors.Wrap(err, "failed to open websocket")

		c.mu.Lock()
		delete(c.dialing, key)
		inFlight.err = dialErr
		close(inFlight.done)
		c.mu.Unlock()

		return nil, dialErr
	}

	c.mu.Lock()
	// Registering under mu orders the deletion in onClose after the insertion below.
	// newClientConn starts the read loop, which can close the socket before this
	// function returns, but onClose takes c.mu and so cannot run until conn is assigned
	// and the registration below is done.
	conn = newClientConn(wsConn, c.tracer, c.m, c.MaxSubConns, c.MaxSendMsgSize, c.stallTimeout, c.Keepalive, func() {
		logger.Debugf("Closing websocket client for [%s@%s]...", src, info.RemotePeerAddress)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.clients[key] == conn {
			delete(c.clients, key)
		}
		delete(c.retired, conn)
	})
	conn.preamble = serverPre
	if c.closed {
		delete(c.dialing, key)
		close(inFlight.done)
		c.mu.Unlock()
		_ = conn.Kill()
		return nil, errors.New("provider is closed")
	}
	c.clients[key] = conn
	delete(c.dialing, key)
	inFlight.conn = conn
	close(inFlight.done)
	c.m.OpenedWebsockets.With(sideLabel, clientSide).Add(1)
	c.mu.Unlock()

	return conn, nil
}

// NewClientStream opens a sub-connection to info.RemotePeerID at info.RemotePeerAddress,
// reusing the cached websocket to that peer and address or dialing a new one. When config is
// not nil, a new websocket is used only if the server's verified TLS certificate belongs to
// info.RemotePeerID, so the stream's RemotePeerID is authenticated; without TLS nothing is.
func (c *MultiplexedProvider) NewClientStream(ctx context.Context, info driver.StreamInfo, src driver.PeerID, config *tls.Config) (s driver.P2PStream, err error) {
	span := trace.SpanFromContext(ctx)
	defer func() {
		if err != nil {
			span.RecordError(err)
		}
	}()
	logger.Debugf("Creating new stream from [%s] to [%s@%s]...", src, info.RemotePeerID, info.RemotePeerAddress)
	u := url.URL{Scheme: schemes[config != nil], Host: info.RemotePeerAddress, Path: "/p2p"}

	conn, err := c.getClientConn(ctx, u.String(), info, src, config)
	if err != nil {
		return nil, err
	}

	return conn.newClientSubConn(ctx, src, info)
}

// Retire makes NewClientStream dial a new websocket for the next stream to peerID, instead of
// reusing a cached one. The cached websockets to peerID keep serving the streams already open
// on them and close when the peer closes them or the provider is closed. A node calls it when
// the peer refuses new work, typically because it drains before it stops, so that a load
// balancer in front of the peer's replicas can route the new websocket to another replica.
func (c *MultiplexedProvider) Retire(peerID driver.PeerID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, conn := range c.clients {
		if key.peerID == peerID {
			delete(c.clients, key)
			c.retired[conn] = struct{}{}
		}
	}
}

func (c *MultiplexedProvider) NewServerStream(writer http.ResponseWriter, request *http.Request, newStreamCallback func(driver.P2PStream)) error {
	expectedPeerID, err := expectedPeerIDFromRequest(request)
	if err != nil {
		return errors.Wrap(err, "failed extracting expected peerID from TLS certificate")
	}

	conn, err := server.OpenWSServerConnWithHeader(writer, request, wireReadLimit(c.MaxRecvMsgSize), localPreambleHeader())
	if err != nil {
		return errors.Wrap(err, "failed to open websocket")
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = conn.Close()
		return errors.New("provider is closed")
	}
	// Registering under mu orders the deletion in onClose after the insertion below.
	var sc *multiplexedServerConn
	sc = newServerConn(conn, expectedPeerID, c.tracer, c.m, c.MaxSubConns, c.MaxSendMsgSize, c.stallTimeout, c.Keepalive, newStreamCallback, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.servers, sc)
	})
	c.servers[sc] = struct{}{}
	c.mu.Unlock()
	c.m.OpenedWebsockets.With(sideLabel, serverSide).Add(1)
	return nil
}

// Client

type multiplexedClientConn struct {
	*multiplexedBaseConn
	// preamble is the server's, from the upgrade response; nil if it sent none. It is set
	// before the connection is published to other goroutines and never changes.
	preamble *preamblepb.Preamble
}

func newClientConn(conn *websocket.Conn, tracer trace.Tracer, m *Metrics, maxSubConns, maxSendMsgSize int, stallTimeout time.Duration, keepalive Keepalive, onClose func()) *multiplexedClientConn {
	c := &multiplexedClientConn{multiplexedBaseConn: newBaseConn(conn, tracer, m, clientSide, maxSubConns, maxSendMsgSize)}
	c.stallTimeout = keepalive.capStall(stallTimeout)
	c.startKeepalive(keepalive)
	go func() {
		c.readIncoming()
		onClose()
	}()
	return c
}

func (c *multiplexedClientConn) newClientSubConn(ctx context.Context, src driver.PeerID, info driver.StreamInfo) (*stream, error) {
	id := strconv.FormatUint(c.subConnID.Add(1), 10)
	spanContext := trace.SpanContextFromContext(ctx)
	marshalledSpanContext, err := tracing.MarshalContext(spanContext)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(StreamMeta{
		ContextID:   info.ContextID,
		SessionID:   info.SessionID,
		PeerID:      src,
		SpanContext: marshalledSpanContext,
		Preamble:    preamble.LocalBytes(),
	})
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	// Kill sets closed before it clears subConns under mu, so a sub-connection registered
	// after this check is still shut down by Kill.
	if c.closed.Load() {
		c.mu.Unlock()
		return nil, errors.New("connection is closed")
	}
	if len(c.subConns) >= c.maxSubConns {
		c.mu.Unlock()
		return nil, errors.Errorf("max sub-connections reached [%d]", c.maxSubConns)
	}
	sc := c.newSubConn(id)
	c.subConns[sc.id] = sc
	c.mu.Unlock()
	logger.Debugf("Created client subconn with id [%s]", sc.id)

	err = c.write(MultiplexedMessage{ID: sc.id, Msg: payload})
	if err != nil {
		_ = sc.Close()
		return nil, errors.Wrap(err, "failed to send meta message")
	}
	logger.Debugf("Stream opened to [%s@%s]", info.RemotePeerID, info.RemotePeerAddress)
	// The sub-connection is cached and reused across multiple calls (e.g. multiple rounds of
	// a protocol), so its lifetime must not be tied to the context of the call that happened
	// to create it: cancelling that per-call context (e.g. on successful completion) would
	// otherwise tear down the sub-connection out from under subsequent, unrelated calls that
	// reuse the same stream. The stream keeps ctx's values, such as the span, but not its
	// cancellation; it serves one session, so they are that session's values.
	s := newStreamWithLimit(context.WithoutCancel(ctx), sc, info, c.maxSendMsgSize)
	s.preamble = c.preamble
	return s, nil
}

func (c *multiplexedClientConn) readIncoming() {
	defer func() {
		// close everything
		err := c.Kill()
		logger.Debugf("Client connection closed: %v", err)
	}()
	for {
		// Declared per iteration on purpose: mm.Msg is handed to another goroutine
		// below, and encoding/json reuses a non-nil []byte field's backing array,
		// so reusing mm would let the next read overwrite a payload still in flight.
		var mm MultiplexedMessage
		c.extendReadDeadline()
		err := readMultiplexedMessage(c.conn, &mm)
		if err != nil {
			logger.Debugf("Client connection errored: %v", err)
			return
		}

		c.mu.RLock()
		sc, ok := c.subConns[mm.ID]
		c.mu.RUnlock()

		switch {
		case !ok && mm.Err == "":
			// it might happen that we receive a message from the server after we have already closed the sub-connection
			// in this case we just ignore the message and drop it
			logger.Warnf("client sub-connection does not exist mmId=%v, dropping message", mm.ID)
			logger.Debugf("dropping message: `%s`", string(mm.Msg))
		case !ok && mm.Err != "":
			logger.Debugf("client sub-connection does not exist mmId=%v, errored: %v", mm.ID, mm.Err)
			c.ackClose(mm.ID)
		case mm.Err != "":
			logger.Debugf("client sub-connection mmId=%v errored: %v", mm.ID, mm.Err)
			_ = sc.shutdown(false, mm.ToError())
		default:
			if !sc.deliver(result{value: mm.Msg}) {
				logger.Warnf("failed to deliver message to sub-connection [%s], closing sub-connection", mm.ID)
				_ = sc.Close()
			}
		}
	}
}

type multiplexedServerConn struct {
	*multiplexedBaseConn
	expectedPeerID driver.PeerID
}

// Server

// newServerConn starts serving conn and calls onClose once its read loop has ended and the
// connection is killed.
func newServerConn(conn *websocket.Conn, expectedPeerID driver.PeerID, tracer trace.Tracer, m *Metrics, maxSubConns, maxSendMsgSize int, stallTimeout time.Duration, keepalive Keepalive, newStreamCallback func(pStream driver.P2PStream), onClose func()) *multiplexedServerConn {
	c := &multiplexedServerConn{
		multiplexedBaseConn: newBaseConn(conn, tracer, m, serverSide, maxSubConns, maxSendMsgSize),
		expectedPeerID:      expectedPeerID,
	}
	c.stallTimeout = keepalive.capStall(stallTimeout)
	c.startKeepalive(keepalive)
	go func() {
		c.readIncoming(newStreamCallback)
		onClose()
	}()
	return c
}

func (c *multiplexedServerConn) readIncoming(newStreamCallback func(pStream driver.P2PStream)) {
	defer func() {
		// close everything
		err := c.Kill()
		logger.Debugf("Server connection closed: %v", err)
	}()
	for {
		// Declared per iteration on purpose: see the note in the client's readIncoming.
		var mm MultiplexedMessage
		if !c.keepalive.enabled() {
			_ = c.conn.SetReadDeadline(time.Now().Add(readTimeout))
		}
		c.extendReadDeadline()
		err := readMultiplexedMessage(c.conn, &mm)
		if err != nil {
			logger.Debugf("Connection errored: %v", err)

			return
		}

		c.mu.RLock()
		sc, ok := c.subConns[mm.ID]
		c.mu.RUnlock()
		logger.Debugf("subconn for [%s] exists [%v]", mm.ID, ok)
		switch {
		case !ok && mm.Err == "":
			c.newServerSubConn(newStreamCallback, mm)
		case !ok && mm.Err != "":
			logger.Debugf("server subconn errored: %v", mm.Err)
			c.ackClose(mm.ID)
		case mm.Err != "":
			logger.Debugf("Server subconn [%s] errored: %v", mm.ID, mm.Err)
			_ = sc.shutdown(false, mm.ToError())
		default:
			if !sc.deliver(result{value: mm.Msg}) {
				logger.Warnf("failed to deliver message to sub-connection [%s], closing sub-connection", mm.ID)
				_ = sc.Close()
			}
		}
	}
}

// newServerSubConn opens a server sub-connection for the first frame of an unknown ID and
// hands its stream to newStreamCallback. It runs on the read loop. It drops frames for IDs in
// closing, rejects the ID with an Err frame when maxSubConns is reached, and rejects it and
// kills the connection when the claimed PeerID does not match expectedPeerID.
func (c *multiplexedServerConn) newServerSubConn(newStreamCallback func(pStream driver.P2PStream), mm MultiplexedMessage) {
	c.mu.Lock()
	// A data frame the client sent before it saw this side close the sub-connection.
	if _, ok := c.closing[mm.ID]; ok {
		c.mu.Unlock()
		logger.Debugf("dropping frame for closed sub-connection [%s]", mm.ID)
		return
	}

	if len(c.subConns) >= c.maxSubConns {
		logger.Warnf("rejecting websocket sub-connection [%s], max sub-connections reached [%d]", mm.ID, c.maxSubConns)
		// the client may already be sending data on it
		c.closing[mm.ID] = struct{}{}
		c.mu.Unlock()
		_ = c.write(MultiplexedMessage{
			ID:  mm.ID,
			Err: "max sub-connections reached",
		})
		return
	}

	var meta StreamMeta
	if err := json.Unmarshal(mm.Msg, &meta); err != nil {
		logger.Errorf("failed to read meta info from [%s]: %v", string(mm.Msg), err)
	}

	// SECURITY INVARIANT: We MUST NOT trust the PeerID provided by the client in the metadata.
	// We MUST verify that it matches the identity extracted from the verified TLS certificate.
	// This prevents PeerID spoofing (Issue #871, #1037).
	if meta.PeerID != c.expectedPeerID {
		logger.Warnf("rejecting websocket sub-connection [%s], claimed peerID [%s] does not match TLS certificate peerID [%s]", mm.ID, meta.PeerID, c.expectedPeerID)
		c.mu.Unlock()
		_ = c.write(MultiplexedMessage{
			ID:  mm.ID,
			Err: "peer identity binding failed",
		})
		_ = c.Kill()
		return
	}
	clientPre, err := peerPreamble(meta.PeerID, meta.Preamble)
	if err != nil {
		logger.Warnf("rejecting websocket sub-connection [%s] from [%s]: %v", mm.ID, meta.PeerID, err)
		c.closing[mm.ID] = struct{}{}
		c.mu.Unlock()
		c.m.RejectedStreams.With(reasonLabel, versionReason).Add(1)
		_ = c.write(MultiplexedMessage{ID: mm.ID, Err: err.Error()})
		return
	}
	logger.Debugf("Read meta info: [%s,%s]: %s", meta.ContextID, meta.SessionID, meta.SpanContext)
	// The sub-connection opens on the read loop, which has no caller; its stream carries only
	// the remote span.
	spanContext := remoteSpanContext(&meta)
	ctx, span := c.tracer.Start(trace.ContextWithRemoteSpanContext(context.Background(), spanContext), "IncomingViewInvocation", tracing.WithAttributes( //nolint:spancheck,forbidigo // span is handed off to subConnWithSpan, whose Close() ends it (see below); a stream accepted on the read loop has no caller's context
		tracing.String(contextIDLabel, defaultContextIDLabel)))

	sc := c.newSubConn(mm.ID)
	c.subConns[mm.ID] = sc
	c.mu.Unlock()
	logger.Debugf("Created server subconn with id [%s]", sc.id)

	logger.Debugf("Accepted stream with remote span context: %v", spanContext)
	s := newStreamWithLimit(ctx, &subConnWithSpan{subConn: sc, span: span}, driver.StreamInfo{
		RemotePeerID:      meta.PeerID,
		RemotePeerAddress: c.conn.RemoteAddr().String(),
		ContextID:         meta.ContextID,
		SessionID:         meta.SessionID,
	}, c.maxSendMsgSize)
	s.preamble = clientPre
	newStreamCallback(s)
} //nolint:spancheck // span is handed off to subConnWithSpan, whose Close() ends it

type multiplexedBaseConn struct {
	writeMu sync.Mutex
	conn    *websocket.Conn

	// mu protects subConns and closing. It is never held across a network write: a peer that
	// stops reading blocks a write for up to writeTimeout, and writes serialize on writeMu.
	mu       sync.RWMutex
	subConns map[SubConnId]*subConn
	// closing holds the IDs this side has closed and the peer has not yet acknowledged with
	// its own Err frame. Frames the peer sent before seeing the close are dropped rather than
	// taken for a new sub-connection.
	// ponytail: a peer that never acknowledges grows this until the connection dies.
	closing   map[SubConnId]struct{}
	subConnID atomic.Uint64

	tracer         trace.Tracer
	m              *Metrics
	side           string
	maxSubConns    int
	maxSendMsgSize int
	closed         atomic.Bool
	writeTimeout   time.Duration
	// stallTimeout bounds how long deliver waits for a sub-connection's reader.
	stallTimeout time.Duration
	keepalive    Keepalive
	// done is closed by Kill and stops the ping loop.
	done chan struct{}
}

func newBaseConn(conn *websocket.Conn, tracer trace.Tracer, m *Metrics, side string, maxSubConns, maxSendMsgSize int) *multiplexedBaseConn {
	c := &multiplexedBaseConn{
		conn:           conn,
		subConns:       make(map[SubConnId]*subConn),
		closing:        make(map[SubConnId]struct{}),
		tracer:         tracer,
		m:              m,
		side:           side,
		maxSubConns:    maxSubConns,
		maxSendMsgSize: maxSendMsgSize,
		writeTimeout:   writeTimeout,
		done:           make(chan struct{}),
	}
	return c
}

// startKeepalive applies k to c: a pong pushes the read deadline forward, and a goroutine
// pings every k.Interval until Kill. It does nothing for a zero k. It runs before the read
// loop starts, since the pong handler belongs to the reader.
func (c *multiplexedBaseConn) startKeepalive(k Keepalive) {
	c.keepalive = k
	if !k.enabled() {
		return
	}
	c.conn.SetPongHandler(func(string) error {
		c.extendReadDeadline()
		return nil
	})
	go func() {
		ticker := time.NewTicker(k.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				// WriteControl may run concurrently with write, see gorilla's Conn.
				if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(k.Timeout)); err != nil {
					logger.Debugf("failed sending websocket ping on [%s]: %v", c.side, err)
				}
			case <-c.done:
				return
			}
		}
	}()
}

// extendReadDeadline gives the next read Interval plus Timeout when c has a keepalive.
// It runs on the read loop, before each read and for each pong.
func (c *multiplexedBaseConn) extendReadDeadline() {
	if c.keepalive.enabled() {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.keepalive.Interval + c.keepalive.Timeout))
	}
}

func (c *multiplexedBaseConn) Kill() error {
	// Avoid closing multiple times
	if c.closed.Swap(true) {
		return nil
	}
	close(c.done)

	c.mu.Lock()
	subConns := make([]*subConn, 0, len(c.subConns))
	for _, sc := range c.subConns {
		subConns = append(subConns, sc)
	}
	clear(c.subConns)
	clear(c.closing)
	c.mu.Unlock()

	// Close the websocket first: it fails any write blocked on an unresponsive peer, which
	// releases the subConn mu that shutdown needs.
	err := c.conn.Close()
	for _, sc := range subConns {
		err = errors.Join(err, sc.shutdown(false, nil))
	}

	return err
}

// ackClose records the peer's acknowledgement of a sub-connection this side closed.
func (c *multiplexedBaseConn) ackClose(id SubConnId) {
	c.mu.Lock()
	delete(c.closing, id)
	c.mu.Unlock()
}

func (c *multiplexedBaseConn) newSubConn(id SubConnId) *subConn {
	c.m.OpenedSubConns.With(sideLabel, c.side).Add(1)
	return &subConn{
		id:           id,
		receiverChan: make(chan result, 100),
		done:         make(chan struct{}),
		parentConn:   c,
	}
}

// readMultiplexedMessage reads the next websocket message and decodes it into mm. The message is
// read whole and then decoded, rather than streamed through gorilla's ReadJSON, which feeds the
// JSON decoder through many small reads. Under the race detector the streamed decode costs time
// superlinear in the payload size, seconds for a few MiB; reading whole keeps it linear and
// also allocates less. The wire format is unchanged: one JSON MultiplexedMessage per message.
func readMultiplexedMessage(conn *websocket.Conn, mm *MultiplexedMessage) error {
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, mm)
}

// write sends msg on the websocket. A failed write leaves the gorilla connection unusable, so
// write closes the socket: the read loop then fails and its deferred Kill shuts down every
// sub-connection and, on the client side, evicts the connection from the provider cache.
// write does not call Kill itself because callers may hold a subConn's mu, which Kill needs.
func (c *multiplexedBaseConn) write(msg any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	err := c.conn.WriteJSON(msg)
	if err != nil {
		_ = c.conn.Close()
	}
	return err
}

// Sub connection

type subConn struct {
	id           SubConnId
	receiverChan chan result
	parentConn   *multiplexedBaseConn

	// mu protects isClosed. writeMultiplexedMessage holds it across the parent write so that
	// shutdown cannot send the Err frame for this ID ahead of an in-flight data frame; the peer
	// would take such a late data frame for a new sub-connection.
	mu       sync.Mutex
	isClosed bool
	// deliverMu keeps shutdown from closing receiverChan while deliver sends on it. It is
	// separate from mu so that writes on the sub-connection go on while deliver waits.
	deliverMu sync.Mutex
	// done is closed by shutdown, before it takes deliverMu, to end a waiting deliver.
	done chan struct{}
}

func (c *subConn) ID() SubConnId {
	return c.id
}

// deliver hands r to the sub-connection's reader. A reader that is behind gets up to
// stallTimeout to take it, so a burst that outpaces a reader that keeps reading loses nothing.
// deliver returns false when the sub-connection is closed or the reader took nothing for
// stallTimeout; the read loop then closes the sub-connection.
func (c *subConn) deliver(r result) bool {
	c.deliverMu.Lock()
	defer c.deliverMu.Unlock()
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.receiverChan <- r:
		return true
	default:
	}
	timer := time.NewTimer(c.parentConn.stallTimeout)
	defer timer.Stop()
	select {
	case c.receiverChan <- r:
		return true
	case <-c.done:
		return false
	case <-timer.C:
		return false
	}
}

// ReadMessage returns the next delivered value. Values delivered before Close are still
// returned after it; once they are drained it returns a CloseAbnormalClosure error.
func (c *subConn) ReadMessage() (messageType int, p []byte, err error) {
	r, ok := <-c.receiverChan
	if !ok {
		return websocket.TextMessage, nil, &websocket.CloseError{Code: websocket.CloseAbnormalClosure, Text: "Closed"}
	}
	return websocket.TextMessage, r.value, r.err
}

func (c *subConn) WriteMessage(_ int, data []byte) error {
	return c.writeMultiplexedMessage(MultiplexedMessage{ID: c.id, Msg: data})
}

func (c *subConn) writeMultiplexedMessage(msg MultiplexedMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.isClosed {
		return websocket.ErrCloseSent
	}

	return c.parentConn.write(msg)
}

// Close closes the sub-connection and tells the peer with an io.EOF Err frame. Until the peer
// acknowledges it, frames that arrive for the ID are dropped. Close is idempotent.
func (c *subConn) Close() error {
	return c.shutdown(true, nil)
}

// shutdown tears the sub-connection down. awaitAck is false when the peer closed it first, in
// which case the Err frame sent here is the acknowledgement and nothing more will arrive.
// peerErr, when not nil, is the peer's error. It reaches the reader together with the close,
// so a Close the reader makes on seeing it is a no-op instead of waiting for an acknowledgement.
// When both sides close at once, the peer's Err frame reaches a sub-connection this side has
// already closed, and shutdown(false) takes it as the acknowledgement.
func (c *subConn) shutdown(awaitAck bool, peerErr error) error {
	p := c.parentConn
	c.mu.Lock()
	if c.isClosed {
		c.mu.Unlock()
		if !awaitAck {
			p.ackClose(c.id)
		}
		return nil
	}
	c.isClosed = true
	close(c.done)
	c.deliverMu.Lock()
	if peerErr != nil {
		select {
		case c.receiverChan <- result{err: peerErr}:
		default:
		}
	}
	close(c.receiverChan)
	c.deliverMu.Unlock()
	// Update subConns and closing before releasing c.mu: a read loop that finds the ID in
	// neither map takes the peer's Err frame for an acknowledgement, and one that finds it in
	// subConns calls shutdown(false), which must then see the ID in closing.
	p.mu.Lock()
	delete(p.subConns, c.id)
	if awaitAck {
		p.closing[c.id] = struct{}{}
	}
	p.mu.Unlock()
	c.mu.Unlock()

	// Send the closing handshake unless the whole connection is being killed; ignore any error.
	if !p.closed.Load() {
		_ = p.write(MultiplexedMessage{ID: c.id, Err: io.EOF.Error()})
	}

	return nil
}

func (mm MultiplexedMessage) ToError() error {
	if mm.Err == "" {
		return nil
	}
	if mm.Err == io.EOF.Error() {
		return io.EOF
	}
	return errors.New(mm.Err)
}

type subConnWithSpan struct {
	*subConn
	span trace.Span
}

func (s *subConnWithSpan) Close() error {
	s.span.End()
	return s.subConn.Close()
}

// wireReadLimit returns the read limit to set on the physical websocket so that a payload of
// maxRecvMsgSize bytes can be received. A payload travels inside a JSON MultiplexedMessage in
// which Msg is base64-encoded (4/3 expansion), plus the envelope. A non-positive
// maxRecvMsgSize means the default of 10 MiB.
func wireReadLimit(maxRecvMsgSize int) int64 {
	if maxRecvMsgSize <= 0 {
		maxRecvMsgSize = defaultMaxDelimitedPayloadSize
	}
	return int64(maxRecvMsgSize)/3*4 + 4 + wireEnvelopeOverhead
}

// wireEnvelopeOverhead is the slack reserved for the JSON envelope (id, field names) around Msg
// and for the varint length that precedes the payload inside Msg.
const wireEnvelopeOverhead = 1024
