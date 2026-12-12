/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package session

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

const defaultReceiveTimeout = 10 * time.Second

var logger = logging.MustGetLogger()

// JSONSession sends and receives JSON-encoded values on a session, under the go context of the
// view context it was made from.
type JSONSession struct {
	s   view.Session
	ctx context.Context
}

// NewJSON returns the session from caller to party, obtained from viewCtx, wrapped in a JSON session.
// Pass viewCtx.Initiator() as caller to use the session of the view initiator.
func NewJSON(viewCtx view.Context, caller view.View, party view.Identity) (*JSONSession, error) {
	s, err := viewCtx.GetSession(caller, party)
	if err != nil {
		return nil, err
	}
	return newJSONSession(s, viewCtx.Context()), nil
}

// NewJSONFromContext wraps the session of viewCtx in a JSON session.
func NewJSONFromContext(viewCtx view.Context) *JSONSession {
	return newJSONSession(viewCtx.Session(), viewCtx.Context())
}

func newJSONSession(s view.Session, ctx context.Context) *JSONSession {
	logger.DebugfContext(ctx, "Open json session to [%s]", logging.Eval(s.Info))
	return &JSONSession{s: s, ctx: ctx}
}

// Receive unmarshals the next message into state; ReceiveWithTimeout with a 10s timeout.
func (j *JSONSession) Receive(state any) error {
	return j.ReceiveWithTimeout(state, defaultReceiveTimeout)
}

// ReceiveWithTimeout unmarshals into state the next message received within d. An error reply
// returns RejectionError's error.
func (j *JSONSession) ReceiveWithTimeout(state any, d time.Duration) error {
	raw, err := j.ReceiveRawWithTimeout(d)
	if err != nil {
		return err
	}
	err = json.Unmarshal(raw, state)
	if err != nil {
		return errors.Wrapf(err, "failed unmarshalling state, len [%d]", len(raw))
	}
	return nil
}

// ReceiveRaw returns the payload of the next message; ReceiveRawWithTimeout with a 10s timeout.
func (j *JSONSession) ReceiveRaw() ([]byte, error) {
	return j.ReceiveRawWithTimeout(defaultReceiveTimeout)
}

// ReceiveRawWithTimeout returns the payload of the next message received within d, or before
// the go context of the session ends. An error reply returns RejectionError's error.
func (j *JSONSession) ReceiveRawWithTimeout(d time.Duration) ([]byte, error) {
	timeout := time.NewTimer(d)
	defer timeout.Stop()

	// TODO: use opts
	logger.DebugfContext(j.ctx, "Wait to receive")
	ch := j.s.Receive()
	var raw []byte
	select {
	case msg := <-ch:
		if msg == nil {
			return nil, errors.Errorf("received message is nil on session [%s]", j.Info().ID)
		}
		if msg.Status == view.ERROR {
			return nil, RejectionError(msg)
		}
		raw = msg.Payload
	case <-timeout.C:
		return nil, errors.Errorf("time out reached on session [%s]", j.Info().ID)
	case <-j.ctx.Done():
		return nil, errors.Wrapf(j.ctx.Err(), "ctx done on session [%s]", j.Info().ID)
	}
	logger.DebugfContext(j.ctx, "json session, received message [%s]", logging.SHA256Base64(raw))
	return raw, nil
}

// Send sends state, marshalled to JSON.
func (j *JSONSession) Send(ctx context.Context, state any) error {
	v, err := json.Marshal(state)
	if err != nil {
		return err
	}
	logger.DebugfContext(ctx, "json session, send message [%s]", logging.SHA256Base64(v))
	return j.s.Send(ctx, v)
}

// SendRaw sends raw as it is.
func (j *JSONSession) SendRaw(ctx context.Context, raw []byte) error {
	logger.DebugfContext(ctx, "json session, send raw message [%s]", logging.SHA256Base64(raw))
	return j.s.Send(ctx, raw)
}

// SendError sends err as an error reply.
func (j *JSONSession) SendError(ctx context.Context, err string) error {
	logger.DebugfContext(ctx, "json session, send error: %s", err)
	return j.s.SendError(ctx, []byte(err))
}

// Session returns the wrapped session.
func (j *JSONSession) Session() view.Session {
	return j.s
}

// Info returns the info of the wrapped session.
func (j *JSONSession) Info() view.SessionInfo {
	return j.s.Info()
}
