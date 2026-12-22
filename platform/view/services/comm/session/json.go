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

// JSONSession sends and receives JSON-encoded values on a session. Each send and receive runs
// under the go context passed to it.
type JSONSession struct {
	s view.Session
}

// NewJSON returns the session from caller to party, obtained from viewCtx, wrapped in a JSON session.
// Pass viewCtx.Initiator() as caller to use the session of the view initiator.
func NewJSON(viewCtx view.Context, caller view.View, party view.Identity) (*JSONSession, error) {
	s, err := viewCtx.GetSession(caller, party)
	if err != nil {
		return nil, err
	}
	logger.DebugfContext(viewCtx.Context(), "Open json session to [%s]", logging.Eval(s.Info))
	return newJSONSession(s), nil
}

// NewJSONFromContext wraps the session of viewCtx in a JSON session.
func NewJSONFromContext(viewCtx view.Context) *JSONSession {
	s := viewCtx.Session()
	logger.DebugfContext(viewCtx.Context(), "Open json session to [%s]", logging.Eval(s.Info))
	return newJSONSession(s)
}

func newJSONSession(s view.Session) *JSONSession {
	return &JSONSession{s: s}
}

// Receive unmarshals the next message into state; ReceiveWithTimeout with a 10s timeout.
func (j *JSONSession) Receive(ctx context.Context, state any) error {
	return j.ReceiveWithTimeout(ctx, state, defaultReceiveTimeout)
}

// ReceiveWithTimeout unmarshals into state the next message received within d, or before ctx
// ends. If the session closes first, the error wraps ErrClosed. An error reply returns
// RejectionError's error.
func (j *JSONSession) ReceiveWithTimeout(ctx context.Context, state any, d time.Duration) error {
	raw, err := j.ReceiveRawWithTimeout(ctx, d)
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
func (j *JSONSession) ReceiveRaw(ctx context.Context) ([]byte, error) {
	return j.ReceiveRawWithTimeout(ctx, defaultReceiveTimeout)
}

// ReceiveRawWithTimeout returns the payload of the next message received within d, or before
// ctx ends. If ctx ends first, the error wraps ctx.Err(); if the session closes first, it wraps
// ErrClosed. An error reply returns RejectionError's error.
func (j *JSONSession) ReceiveRawWithTimeout(ctx context.Context, d time.Duration) ([]byte, error) {
	timeoutCtx, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	logger.DebugfContext(ctx, "Wait to receive")
	ch := j.s.Receive()
	var raw []byte
	select {
	case msg, ok := <-ch:
		if !ok {
			return nil, errors.Wrapf(ErrClosed, "session [%s] receive channel is closed", j.Info().ID)
		}
		if msg == nil {
			return nil, errors.Errorf("received message is nil on session [%s]", j.Info().ID)
		}
		if msg.Status == view.ERROR {
			return nil, RejectionError(msg)
		}
		raw = msg.Payload
	case <-timeoutCtx.Done():
		if err := ctx.Err(); err != nil {
			return nil, errors.Wrapf(err, "ctx done on session [%s]", j.Info().ID)
		}
		return nil, errors.Errorf("time out reached on session [%s]", j.Info().ID)
	}
	logger.DebugfContext(ctx, "json session, received message [%s]", logging.SHA256Base64(raw))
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
