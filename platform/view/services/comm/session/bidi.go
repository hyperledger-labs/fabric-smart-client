/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package session

import (
	"context"
	"encoding/base64"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/nonce"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// LocalBidirectionalChannel is a bidirectional channel that is used to simulate
// a session between two views (let's call them L and R) running in the same process.
// Closing one session closes only that end, as with a network session. The channel its Receive
// returns is closed, which also ends a read already waiting on it. Its own sends, and the other
// session's sends to it, return an error wrapping ErrClosed. The other session can still read
// what was sent to it before.
type LocalBidirectionalChannel struct {
	left  view.Session
	right view.Session
}

// NewLocalBidirectionalChannel returns a channel whose two sessions carry messages of the
// view context contextID to each other. The sessions have no remote endpoint or PKI ID.
func NewLocalBidirectionalChannel(contextID string) (*LocalBidirectionalChannel, error) {
	ID, err := nonce.Random()
	if err != nil {
		return nil, errors.Wrap(err, "failed to generate session ID")
	}
	lr := newPipe()
	rl := newPipe()

	info := view.SessionInfo{
		ID: base64.StdEncoding.EncodeToString(ID),
	}
	return &LocalBidirectionalChannel{
		left: &localSession{
			contextID: contextID,
			info:      info,
			in:        rl,
			out:       lr,
		},
		right: &localSession{
			contextID: contextID,
			info:      info,
			in:        lr,
			out:       rl,
		},
	}, nil
}

// LeftSession returns the session from the L to R
func (c *LocalBidirectionalChannel) LeftSession() view.Session {
	return c.left
}

// RightSession returns the session from the R to L
func (c *LocalBidirectionalChannel) RightSession() view.Session {
	return c.right
}

// pipe carries messages one way. The session that reads it closes it.
type pipe struct {
	ch   chan *view.Message
	done chan struct{}
	// mu is held for reading by a send and for writing by close, so ch is never closed
	// under a send.
	mu   sync.RWMutex
	once sync.Once
}

func newPipe() *pipe {
	return &pipe{ch: make(chan *view.Message, 10), done: make(chan struct{})}
}

func (p *pipe) closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// send waits for buffer room until ctx ends, and fails with ErrClosed if the pipe is closed or
// closes in the meantime, or if the sending session closes, which closes senderDone.
func (p *pipe) send(ctx context.Context, msg *view.Message, senderDone <-chan struct{}) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if !p.closed() {
		select {
		case p.ch <- msg:
			return nil
		case <-p.done:
		case <-senderDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.Wrapf(ErrClosed, "session [%s] is closed", msg.SessionID)
}

// close releases the sends waiting for buffer room, then closes ch.
func (p *pipe) close() {
	p.once.Do(func() {
		close(p.done)
		p.mu.Lock()
		defer p.mu.Unlock()
		close(p.ch)
	})
}

// localSession is a local session that is used to simulate a session between two views.
// It reads from in and writes to out, the other session's in.
type localSession struct {
	contextID string
	info      view.SessionInfo
	in        *pipe
	out       *pipe
}

func (s *localSession) Info() view.SessionInfo {
	info := s.info
	info.Closed = s.in.closed()
	return info
}

func (s *localSession) Send(ctx context.Context, payload []byte) error {
	return s.sendWithStatus(ctx, payload, view.OK)
}

func (s *localSession) SendError(ctx context.Context, payload []byte) error {
	return s.sendWithStatus(ctx, payload, view.ERROR)
}

func (s *localSession) sendWithStatus(ctx context.Context, payload []byte, status int32) error {
	if s.in.closed() {
		return errors.Wrapf(ErrClosed, "session [%s] is closed", s.info.ID)
	}
	// A cancelled ctx fails even when the buffer has room.
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.out.send(ctx, &view.Message{
		SessionID:    s.info.ID,
		ContextID:    s.contextID,
		FromEndpoint: s.info.RemoteEndpoint,
		FromPKID:     s.info.RemotePKID,
		Status:       status,
		Payload:      payload,
		Ctx:          ctx,
	}, s.in.done)
}

func (s *localSession) Receive() <-chan *view.Message {
	return s.in.ch
}

func (s *localSession) Close() {
	s.in.close()
}
