/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import (
	"bytes"
	"context"
	goio "io"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/commpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/io"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

const (
	masterSession                    = "master of puppets I'm pulling your strings"
	contextIDLabel tracing.LabelName = "context_id"
	sessionIDLabel tracing.LabelName = "session_id"

	// DefaultDispatcherWorkers is the number of dispatcher goroutines. A single one keeps the
	// messages of each session in arrival order.
	DefaultDispatcherWorkers = 1

	// closedSessionTTL is how long messages for a session that closed on its own are dropped. Such
	// messages continue a protocol the session can no longer serve, so the master session must not
	// start a new responder for them. A session closed by Close is not remembered: its view finished
	// the protocol, so the next message for its key starts a new one, as when a peer reuses a fixed
	// session ID.
	closedSessionTTL = time.Minute
)

var errStreamNotFound = errors.New("stream not found")

var logger = logging.MustGetLogger()

type messageWithStream struct {
	message *view.Message
	stream  *streamHandler
}

type P2PNode struct {
	host             driver.P2PHost
	incomingMessages chan *messageWithStream
	streamsMutex     sync.RWMutex
	streams          map[driver.StreamHash][]*streamHandler
	dispatchMutex    sync.Mutex
	sessionsMutex    sync.Mutex
	sessions         map[string]*NetworkStreamSession
	// selfClosed maps the registry key of each session that closed on its own to when it closed,
	// see closedSessionTTL. Guarded by sessionsMutex.
	selfClosed map[string]time.Time
	handlersWg sync.WaitGroup
	dispatchWg sync.WaitGroup
	ctx        context.Context
	cancel     context.CancelFunc
	isStopping bool
	// stopped is closed once the teardown that the first Stop begins has finished.
	stopped                    chan struct{}
	m                          *Metrics
	numWorkers                 int
	incomingMessagesBufferSize int
	streamReaderBufferSize     int
	maxRecvMsgSize             int
	maxSendMsgSize             int
	// sharedStreams is set when the host multiplexes many sessions on one stream, see host.SharedStreamsHost.
	sharedStreams bool
	// newStreams lets the senders that find no stream to a peer of a sharedStreams host wait for
	// one new stream instead of opening one each, keyed by stream hash.
	newStreams singleflight.Group
	// masterDropping is set while the master session's queue is full, so only the
	// first drop logs a Warn.
	masterDropping atomic.Bool
}

func NewNode(ctx context.Context, h driver.P2PHost, metricsProvider metrics.Provider) (*P2PNode, error) {
	return NewNodeWithConfig(ctx, h, metricsProvider, &config{
		incomingMessagesBufferSize: DefaultIncomingMessagesBufferSize,
		streamReaderBufferSize:     DefaultStreamReaderBufferSize,
		maxRecvMsgSize:             DefaultMaxMessageSize,
		maxSendMsgSize:             DefaultMaxMessageSize,
	})
}

func NewNodeWithConfig(ctx context.Context, h driver.P2PHost, metricsProvider metrics.Provider, cfg *config) (*P2PNode, error) {
	nodeCtx, cancel := context.WithCancel(ctx)
	p := &P2PNode{
		host:                       h,
		incomingMessages:           make(chan *messageWithStream, cfg.incomingMessagesBufferSize),
		streams:                    make(map[driver.StreamHash][]*streamHandler),
		sessions:                   make(map[string]*NetworkStreamSession),
		selfClosed:                 make(map[string]time.Time),
		stopped:                    make(chan struct{}),
		ctx:                        nodeCtx,
		cancel:                     cancel,
		m:                          newMetrics(metricsProvider),
		numWorkers:                 DefaultDispatcherWorkers,
		incomingMessagesBufferSize: cfg.incomingMessagesBufferSize,
		streamReaderBufferSize:     cfg.streamReaderBufferSize,
		maxRecvMsgSize:             cfg.maxRecvMsgSize,
		maxSendMsgSize:             cfg.maxSendMsgSize,
	}
	if sh, ok := h.(driver.SharedStreamsHost); ok {
		p.sharedStreams = sh.SharedStreams()
	}
	if err := h.Start(ctx, p.handleIncomingStream); err != nil {
		cancel()
		return nil, err
	}
	return p, nil
}

func (p *P2PNode) Start(ctx context.Context) {
	// Start a bounded number of dispatch workers
	logger.Debugf("starting [%d] p2p comm dispatch workers...", p.numWorkers)
	for i := 0; i < p.numWorkers; i++ {
		p.dispatchWg.Add(1)
		go p.dispatchMessages(ctx)
	}
	go func() {
		<-ctx.Done()
		_ = p.Stop(ctx) // ctx is done: begins the teardown without waiting for it
	}()
}

// Stop stops the node: it cancels the node context, closes the host and every stream, and
// waits for the stream handlers and the dispatch workers to return. It returns once they
// have or when ctx is done, whichever comes first; the teardown goes on in the background
// then, and Stop returns an error wrapping ctx.Err(). Every call waits for the one teardown
// that the first call, or the cancellation of the context passed to Start, begins.
func (p *P2PNode) Stop(ctx context.Context) error {
	p.streamsMutex.Lock()
	if !p.isStopping {
		p.isStopping = true
		// The teardown outlives ctx: a Stop that gives up waiting leaves it running.
		go p.teardown(context.WithoutCancel(ctx))
	}
	p.streamsMutex.Unlock()

	select {
	case <-p.stopped:
		return nil
	case <-ctx.Done():
		return errors.Wrap(ctx.Err(), "stopped waiting for the p2p node teardown")
	}
}

func (p *P2PNode) teardown(ctx context.Context) {
	defer close(p.stopped)
	p.cancel()

	_ = p.host.Close()

	p.streamsMutex.Lock()
	for _, streams := range p.streams {
		for _, stream := range streams {
			stream.close(ctx)
		}
	}
	p.streamsMutex.Unlock()

	p.handlersWg.Wait()
	close(p.incomingMessages)
	p.dispatchWg.Wait()
}

func (p *P2PNode) dispatchMessages(ctx context.Context) {
	defer p.dispatchWg.Done()
	for {
		select {
		case msg, ok := <-p.incomingMessages:
			if !ok {
				logger.Debugf("channel closed, returning")
				return
			}

			logger.Debugf("dispatch message for context [%s] from [%s,%s] on session [%s]", msg.message.ContextID, msg.message.FromEndpoint, view.Identity(msg.message.FromPKID), msg.message.SessionID)

			p.dispatchMutex.Lock()

			p.sessionsMutex.Lock()
			internalSessionID := computeInternalSessionID(msg.message.SessionID, msg.message.FromPKID)
			logger.Debugf("dispatch message on internal session [%s]", internalSessionID)
			sess, in := p.sessions[internalSessionID]
			if in {
				logger.Debugf("internal session exists [%s]", internalSessionID)
				sess.mutex.Lock()
				if sess.isClosed() {
					sess.mutex.Unlock()
					in = false
					logger.Debugf("internal session [%s] is closed", internalSessionID)
				} else {
					logger.Debugf("internal session [%s] is open, updating session info", internalSessionID)
					sess.callerViewID = msg.message.Caller
					sess.contextID = msg.message.ContextID
					sess.endpointAddress = msg.message.FromEndpoint
					sess.mutex.Unlock()
				}
			} else {
				logger.Debugf("internal session [%s] not found", internalSessionID)
			}
			closedAt, selfClosed := p.selfClosed[internalSessionID]
			p.sessionsMutex.Unlock()

			if !in && selfClosed && time.Since(closedAt) < closedSessionTTL {
				p.dispatchMutex.Unlock()
				p.m.DroppedMessages.Add(1)
				logger.Debugf("dropping message from %s for session [%s]: the session closed", msg.message.Caller, msg.message.SessionID)
				continue
			}

			if !in {
				logger.Debugf("internal session does not exists [%s], dispatching to master session", internalSessionID)
				sess, _ = p.getOrCreateSession(masterSession, "", "", "", nil, []byte{}, nil, false)
			} else {
				p.retireIfDraining(msg.message)
			}
			p.dispatchMutex.Unlock()

			// here we know that msg.stream is used for session:
			// 1) increment the used counter for msg.stream
			// 2) add msg.stream to the list of streams used by session
			sess.lease(msg.stream)

			logger.Debugf("Attempting to enqueue message for session [%s] (internal session exists: %v)", internalSessionID, in)
			delivered := sess.enqueue(msg.message)
			logger.Debugf("Enqueue result for session [%s]: %v", internalSessionID, delivered)
			if delivered {
				logger.Debugf("pushing message to [%s], [%s]", internalSessionID, msg.message)
				if !in {
					p.masterDropping.Store(false)
				}
			} else {
				p.m.DroppedMessages.Add(1)
				// A full queue means the consumer stopped draining. Closing the session keeps a
				// later message from being delivered after the dropped one, so only the drop
				// that starts the close logs a Warn. The master session stays open, or the node
				// would stop accepting new sessions.
				switch {
				case in && sess.closeAsync():
					logger.Warnf("dropping message from %s for session [%s]: queue full, closing the session", msg.message.Caller, msg.message.SessionID)
				case in:
					logger.Debugf("dropping message from %s for session [%s]: the session is closing", msg.message.Caller, msg.message.SessionID)
				case !p.masterDropping.Swap(true):
					logger.Warnf("dropping messages for the master session from %s: queue full, new sessions are dropped", msg.message.Caller)
				default:
					logger.Debugf("dropping message from %s for the master session: queue full", msg.message.Caller)
				}
			}

		case <-ctx.Done():
			logger.Info("closing p2p comm dispatcher...")
			return
		case <-p.ctx.Done():
			logger.Info("closing p2p comm dispatcher (node stopped)...")
			return
		}
	}
}

// DrainingPrefix starts the payload of the error a draining peer replies to a first message it
// refuses. The view layer's p2p service sends these replies.
const DrainingPrefix = session.ReasonDraining + ": "

// retireIfDraining retires the host's connections to the sender of msg when msg is a draining
// peer's refusal of a session this node opened, so that the next session to that peer dials
// again and can reach another replica behind a load balancer. The refusal still reaches the
// session. Only a rejection counts: it has an empty caller, unlike an error a peer's view sends.
func (p *P2PNode) retireIfDraining(msg *view.Message) {
	if msg.Status != view.ERROR || len(msg.Caller) != 0 || !bytes.HasPrefix(msg.Payload, []byte(DrainingPrefix)) {
		return
	}
	if r, ok := p.host.(driver.RetiringHost); ok {
		logger.Infof("peer [%s] is draining, new sessions to it use a new connection", view.Identity(msg.FromPKID))
		r.Retire(driver.PeerID(msg.FromPKID))
	}
}

// sendWithCachedStreams sends msg on the first live cached stream for streamHash that accepts
// it, and leases that stream to sess. It returns the streams it tried, and an error wrapping
// errStreamNotFound if none accepted msg.
func (p *P2PNode) sendWithCachedStreams(streamHash string, msg proto.Message, sess *NetworkStreamSession) ([]*streamHandler, error) {
	if len(streamHash) == 0 {
		logger.Debugf("empty stream hash probably because of uninitialized data. New stream must be created.")
		return nil, errors.Wrap(errStreamNotFound, "stream hash is empty")
	}
	p.streamsMutex.RLock()
	streams := p.streams[streamHash]
	streamsCopy := make([]*streamHandler, len(streams))
	copy(streamsCopy, streams)
	totalNumStreams := len(p.streams)
	p.streamsMutex.RUnlock()

	logger.Debugf("send msg to stream hash [%s] of [%d] with #stream [%d]", streamHash, totalNumStreams, len(streamsCopy))
	var tried []*streamHandler
	for _, stream := range streamsCopy {
		if stream.isDead() || stream.isClosed() {
			continue
		}
		tried = append(tried, stream)
		err := stream.send(msg)
		if err == nil {
			logger.Debugf("sent msg with stream [%s]", stream.stream.Hash())
			if sess != nil {
				sess.lease(stream)
			}
			return tried, nil
		}
		// TODO: handle the case in which there's an error
		logger.Warnf("error while sending message to stream with hash [%s], trying the next one: %s", streamHash, err)
	}

	return tried, errors.Wrapf(errStreamNotFound, "all [%d] streams for hash [%s] failed to send", len(streamsCopy), streamHash)
}

// sendTo sends the passed messaged to the p2p peer with the passed ID.
// If no address is specified, then p2p will use one of the IP addresses associated to the peer in its peer store.
// If an address is specified, then the peer store will be updated with the passed address.
func (p *P2PNode) sendTo(ctx context.Context, info driver.StreamInfo, msg proto.Message, sess *NetworkStreamSession) error {
	logger.Debugf("send to [%s:%s:%s]", info.SessionID, info.RemotePeerID, info.RemotePeerAddress)
	streamHash := p.host.StreamHash(info)
	logger.Debugf("for stream hash [%s]: [%s]", info.SessionID, streamHash)
	tried, err := p.sendWithCachedStreams(streamHash, msg, sess)
	if !errors.Is(err, errStreamNotFound) {
		return errors.Wrap(err, "error while sending message to cached stream")
	}

	sh, err := p.newOutgoingStream(ctx, info, streamHash, tried...)
	if err != nil {
		return err
	}

	if sess != nil {
		logger.Debugf("register handle [%s]", info.SessionID)
		sess.lease(sh)
	}

	logger.Debugf("send message on stream [%s]", info.SessionID)
	err = sh.send(msg)
	if err != nil {
		return errors.Wrap(err, "error while sending message to freshly created stream")
	}
	return nil
}

// newOutgoingStream opens a stream for info and starts reading from it. On a sharedStreams host,
// concurrent callers with the same stream hash share one stream: otherwise a burst of first
// sessions to a peer would open a stream per session, and libp2p resets those beyond its limit of
// inbound streams per protocol and peer. The callers that share a stream also share the result
// of the dial made with the first caller's ctx, including its error, and wait for it whatever
// their own ctx. A caller that missed the stream cache while a dial was in flight, and arrives
// once it ended, gets the stream it opened: the shared dial first looks for a live stream
// other than the ones in tried, the streams the caller has already failed to send on.
func (p *P2PNode) newOutgoingStream(ctx context.Context, info driver.StreamInfo, streamHash driver.StreamHash, tried ...*streamHandler) (*streamHandler, error) {
	open := func() (*streamHandler, error) {
		logger.Debugf("new stream [%s]", info.SessionID)
		nwStream, err := p.host.NewStream(ctx, info)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to create new stream to [%s]", info.RemotePeerID)
		}
		p.m.OpenedStreams.Add(1)
		return p.handleOutgoingStream(nwStream), nil
	}
	if !p.sharedStreams || len(streamHash) == 0 {
		return open()
	}
	v, err, _ := p.newStreams.Do(streamHash, func() (any, error) {
		if sh := p.liveStream(streamHash, tried); sh != nil {
			return sh, nil
		}
		return open()
	})
	if err != nil {
		return nil, err
	}
	sh, _ := v.(*streamHandler)
	return sh, nil
}

// liveStream returns the first stream for streamHash that is neither dead nor closed nor in
// skip, or nil.
func (p *P2PNode) liveStream(streamHash driver.StreamHash, skip []*streamHandler) *streamHandler {
	p.streamsMutex.RLock()
	defer p.streamsMutex.RUnlock()
	for _, sh := range p.streams[streamHash] {
		if !sh.isDead() && !sh.isClosed() && !slices.Contains(skip, sh) {
			return sh
		}
	}
	return nil
}

// streamPreamble returns the preamble the peer sent on the first live stream for info, the one
// sendTo uses next, opening a stream if there is none, and leases the stream to session. On
// WebSocket that stream belongs to the session; on libp2p it is shared by every session to the
// peer, whose replicas share its peer ID.
// ponytail: libp2p may send on another live stream to a replica of another release; pin the
// session to its negotiated stream if replicas of different releases must run behind one ID.
func (p *P2PNode) streamPreamble(ctx context.Context, info driver.StreamInfo, sess *NetworkStreamSession) (*preamblepb.Preamble, error) {
	hash := p.host.StreamHash(info)
	var sh *streamHandler
	p.streamsMutex.RLock()
	for _, s := range p.streams[hash] {
		if !s.isDead() && !s.isClosed() {
			sh = s
			break
		}
	}
	p.streamsMutex.RUnlock()
	if sh == nil {
		var err error
		if sh, err = p.newOutgoingStream(ctx, info, hash); err != nil {
			return nil, err
		}
	}
	sess.lease(sh)
	return sh.preamble, nil
}

func (p *P2PNode) handleOutgoingStream(stream driver.P2PStream) *streamHandler {
	return p.handleStream(stream)
}

func (p *P2PNode) handleIncomingStream(stream driver.P2PStream) {
	p.handleStream(stream)
}

func (p *P2PNode) handleStream(stream driver.P2PStream) *streamHandler {
	sh := &streamHandler{
		stream: stream,
		reader: io.NewVarintProtoReader(stream, p.streamReaderBufferSize, p.maxRecvMsgSize),
		writer: io.NewVarintProtoWriter(stream, p.maxSendMsgSize),
		node:   p,
	}
	if ps, ok := stream.(driver.PreambleStream); ok {
		sh.preamble = ps.Preamble()
	}

	streamHash := stream.Hash()
	p.streamsMutex.Lock()
	logger.Debugf(
		"adding new stream handler to hash [%s](of [%d]) with #handlers [%d]",
		streamHash,
		len(p.streams),
		len(p.streams[streamHash]),
	)
	p.streams[streamHash] = append(p.streams[streamHash], sh)
	p.m.StreamHashes.Set(float64(len(p.streams)))
	p.m.ActiveStreams.Add(1)
	p.streamsMutex.Unlock()

	p.handlersWg.Add(1)
	go sh.handleIncoming()

	return sh
}

type streamHandler struct {
	lock   sync.Mutex
	stream driver.P2PStream
	reader io.ProtoReaderCloser
	writer io.ProtoWriterCloser
	node   *P2PNode
	wg     sync.WaitGroup
	refCtr atomic.Int64
	closed atomic.Bool
	dead   atomic.Bool
	// preamble is what the peer sent when the stream opened, nil if it sent none.
	preamble *preamblepb.Preamble
}

func (s *streamHandler) isClosed() bool {
	return s.closed.Load()
}

func (s *streamHandler) isDead() bool {
	return s.dead.Load()
}

func (s *streamHandler) tryLease() bool {
	for {
		curr := s.refCtr.Load()
		if s.isClosed() || s.isDead() {
			return false
		}
		if s.refCtr.CompareAndSwap(curr, curr+1) {
			return true
		}
	}
}

func (s *streamHandler) release() {
	// A shared stream can still carry a reply to another session, so it is not closed here.
	if s.refCtr.Add(-1) == 0 && !s.node.sharedStreams {
		s.close(context.TODO())
	}
}

func (s *streamHandler) send(msg proto.Message) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.isClosed() {
		return errors.New("stream handler is closed")
	}
	logger.Debugf("sending message to stream [%s]", s.stream.Hash())
	if err := s.writer.WriteMsg(msg); err != nil {
		return errors.Wrapf(err, "failed sending message to stream [%s]", s.stream.Hash())
	}
	return nil
}

func (s *streamHandler) isStopping() bool {
	s.node.streamsMutex.RLock()
	defer s.node.streamsMutex.RUnlock()
	return s.node.isStopping
}

func (s *streamHandler) handleIncoming() {
	s.node.m.StreamHandlers.Add(1)
	defer s.node.m.StreamHandlers.Add(-1)
	defer s.node.handlersWg.Done()
	s.wg.Add(1)
	defer s.wg.Done()
	for {
		msg := &commpb.ViewPacket{}
		err := s.reader.ReadMsg(msg)
		if err != nil {
			if s.isStopping() {
				logger.Debugf("error reading message while closing, ignoring [%s]", err)
				break
			}
			// A clean EOF from the remote and a handler closed locally are normal ends of a stream.
			if !s.isClosed() && !errors.Is(err, goio.EOF) {
				s.node.m.StreamReadErrors.Add(1)
			}

			streamHash := s.stream.Hash()
			if logger.IsEnabledFor(logging.DebugLevel) {
				logger.Debugf("error reading message from stream [%s]: [%s][%s]", streamHash, err, debug.Stack())
			}

			// Mark as dead immediately to prevent new leases
			s.dead.Store(true)

			// remove stream handler
			s.node.streamsMutex.Lock()
			logger.Debugf("removing stream [%s], total streams found: %d", streamHash, len(s.node.streams[streamHash]))
			found := false
			for i, thisSH := range s.node.streams[streamHash] {
				if thisSH == s {
					s.node.streams[streamHash] = append(s.node.streams[streamHash][:i], s.node.streams[streamHash][i+1:]...)
					if len(s.node.streams[streamHash]) == 0 {
						delete(s.node.streams, streamHash)
					}
					s.node.m.StreamHashes.Set(float64(len(s.node.streams)))
					s.node.m.ActiveStreams.Add(-1)
					found = true
					break
				}
			}
			s.node.streamsMutex.Unlock()

			logger.Debugf("stream handler to remove for hash [%s], found [%v]", streamHash, found)
			s.dropFromSessions()
			break
		}
		logger.Debugf("incoming message for context [%s] from [%s] on session [%s]", msg.ContextID, msg.Caller, msg.SessionID)

		// Log before attempting to send to incomingMessages channel
		logger.Debugf("Attempting to send message to incomingMessages channel for session [%s]", msg.SessionID)

		select {
		case s.node.incomingMessages <- &messageWithStream{
			message: &view.Message{
				ContextID:    msg.ContextID,
				SessionID:    msg.SessionID,
				Status:       msg.Status,
				Payload:      msg.Payload,
				Caller:       msg.Caller,
				Protocol:     msg.Protocol,
				Versions:     msg.Versions,
				FromEndpoint: s.stream.RemotePeerAddress(),
				FromPKID:     []byte(s.stream.RemotePeerID()),
				Ctx:          s.stream.Context(),
			},
			stream: s,
		}:
			logger.Debugf("Successfully sent message to incomingMessages channel for session [%s]", msg.SessionID)
		case <-s.node.ctx.Done():
			logger.Debugf("dropping incoming message because node is stopping")
			return
		}
	}
	// Ensure stream is closed when we break out of the loop
	if !s.isStopping() {
		s.close(context.Background())
	}
}

// dropFromSessions removes the dead stream from every session holding it.
// ponytail: scans all sessions per dead stream; index sessions by stream if that shows up in profiles.
func (s *streamHandler) dropFromSessions() {
	s.node.sessionsMutex.Lock()
	sessions := make([]*NetworkStreamSession, 0, len(s.node.sessions))
	for _, sess := range s.node.sessions {
		sessions = append(sessions, sess)
	}
	s.node.sessionsMutex.Unlock()
	for _, sess := range sessions {
		sess.dropDeadStream(s)
	}
}

func (s *streamHandler) close(_ context.Context) {
	if s.closed.Swap(true) {
		return
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	if err := s.stream.Close(); err != nil {
		logger.Errorf("error closing stream [%s]: [%s]", s.stream.Hash(), err)
	}
	s.node.m.ClosedStreams.Add(1)
}

// ConvertAddress converts an address of the form `/ip4/host/tcp/port` to an address of the form `host:port`.
// The function returns an error if the input is not in expected format.
func ConvertAddress(addr string) (string, error) {
	parts := strings.Split(addr, "/")
	if len(parts) != 5 {
		return "", errors.Errorf("unexpected address found [%s]", addr)
	}
	return parts[2] + ":" + parts[4], nil
}
