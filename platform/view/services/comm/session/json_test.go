/*
Copyright IBM Corp. All Rights Reserved.
SPDX-License-Identifier: Apache-2.0
*/
package session

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func newTestJSONSession(t *testing.T, ch chan *view.Message) *JSONSession {
	t.Helper()
	s := &mockSession{ch: ch}
	return newJSONSession(s)
}

func TestJSONSession_ReceiveSuccess(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message, 1)
	type payload struct{ Name string }
	data := `{"Name":"test"}`
	ch <- &view.Message{Payload: []byte(data), Status: view.OK}
	js := newTestJSONSession(t, ch)
	var result payload
	require.NoError(t, js.Receive(t.Context(), &result))
	require.Equal(t, "test", result.Name)
}

func TestJSONSession_ReceiveTimeout(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message)
	js := newTestJSONSession(t, ch)
	err := js.ReceiveWithTimeout(t.Context(), nil, 50*time.Millisecond)
	require.Error(t, err)
	require.Contains(t, err.Error(), "time out reached")
}

func TestJSONSession_ReceiveErrorMessage(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message, 1)
	ch <- &view.Message{Payload: []byte("remote error"), Status: view.ERROR}
	js := newTestJSONSession(t, ch)
	var result any
	err := js.Receive(t.Context(), &result)
	require.Error(t, err)
	require.Contains(t, err.Error(), "received error from remote")
}

func TestJSONSession_ReceiveNilMessage(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message, 1)
	ch <- nil
	js := newTestJSONSession(t, ch)
	var result any
	err := js.Receive(t.Context(), &result)
	require.Error(t, err)
	require.Contains(t, err.Error(), "received message is nil")
}

func TestJSONSession_ReceiveClosedChannel(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message)
	close(ch)
	js := newTestJSONSession(t, ch)
	var result any
	require.ErrorIs(t, js.Receive(t.Context(), &result), ErrClosed)
}

func TestJSONSession_ReceiveInvalidJSON(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message, 1)
	ch <- &view.Message{Payload: []byte("not-json"), Status: view.OK}
	js := newTestJSONSession(t, ch)
	var result map[string]string
	err := js.Receive(t.Context(), &result)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed unmarshalling state")
}

func TestJSONSession_Send(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	js := newJSONSession(ch.LeftSession())
	type payload struct{ Name string }
	require.NoError(t, js.Send(t.Context(), payload{Name: "hello"}))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.Contains(c, string(msg.Payload), "hello")
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestJSONSession_SendError(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	js := newJSONSession(ch.LeftSession())
	require.NoError(t, js.SendError(t.Context(), "something failed"))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.EqualValues(c, view.ERROR, msg.Status)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestJSONSession_SendRaw(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	js := newJSONSession(ch.LeftSession())
	raw := []byte("raw bytes")
	require.NoError(t, js.SendRaw(t.Context(), raw))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.Equal(c, raw, msg.Payload)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestJSONSession_Info(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	js := newJSONSession(ch.LeftSession())
	require.Equal(t, ch.LeftSession().Info().ID, js.Info().ID)
}

func TestJSONSession_Session(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	js := newJSONSession(left)
	require.Equal(t, left, js.Session())
}

// TestJSONSession_ContextCancelled checks that cancelling ctx ends a blocked
// receive at once, long before its timeout.
func TestJSONSession_ContextCancelled(t *testing.T) {
	t.Parallel()
	js := newTestJSONSession(t, make(chan *view.Message))
	ctx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		var result any
		errCh <- js.ReceiveWithTimeout(ctx, &result, time.Hour)
	}()
	cancel()
	select {
	case err := <-errCh:
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorContains(t, err, "ctx done on session")
	case <-time.After(5 * time.Second):
		require.Fail(t, "receive did not return when ctx was cancelled")
	}
}

// TestJSONSession_TimeoutBeforeContext checks that d ends a receive whose
// ctx is still live, with the timeout error and not the ctx's.
func TestJSONSession_TimeoutBeforeContext(t *testing.T) {
	t.Parallel()
	js := newTestJSONSession(t, make(chan *view.Message))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err := js.ReceiveRawWithTimeout(ctx, 10*time.Millisecond)
	require.ErrorContains(t, err, "time out reached on session")
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, ctx.Err())
}

func TestJSONSession_ReceiveRaw(t *testing.T) {
	t.Parallel()
	ch := make(chan *view.Message, 1)
	ch <- &view.Message{Payload: []byte("raw"), Status: view.OK}
	js := newTestJSONSession(t, ch)
	raw, err := js.ReceiveRaw(t.Context())
	require.NoError(t, err)
	require.Equal(t, []byte("raw"), raw)
}

func TestNewJSONFromContext(t *testing.T) {
	t.Parallel()
	msgCh := make(chan *view.Message, 1)
	ctx := &mockContext{s: &mockSession{ch: msgCh}}
	js := NewJSONFromContext(ctx)
	require.NotNil(t, js)
}

// TestJSONSession_ReceiveFailureIsReturnedNotLogged checks that a failed
// receive returns an error naming the session and logs nothing above Debug:
// the caller decides whether the failure is worth reporting.
func TestJSONSession_ReceiveFailureIsReturnedNotLogged(t *testing.T) { //nolint:paralleltest // swaps the package logger
	tests := []struct {
		name    string
		cancel  bool // cancel the session's context before receiving
		send    bool // deliver msg, even when nil
		msg     *view.Message
		wantErr string
	}{
		{name: "nil message", send: true, wantErr: "received message is nil on session [s1]"},
		{name: "rejection", send: true, msg: &view.Message{Status: view.ERROR, Payload: []byte("no")}, wantErr: "received error from remote"},
		{name: "timeout", wantErr: "time out reached on session [s1]"},
		{name: "ctx done", cancel: true, wantErr: "ctx done on session [s1]"},
	}
	for _, tc := range tests { //nolint:paralleltest // swaps the package logger
		t.Run(tc.name, func(t *testing.T) {
			logs := recordLogs(t)
			ch := make(chan *view.Message, 1)
			if tc.send {
				ch <- tc.msg
			}
			ctx, cancel := context.WithCancel(t.Context())
			if tc.cancel {
				cancel()
			}
			defer cancel()
			js := newJSONSession(&mockSession{ch: ch, id: "s1"})

			_, err := js.ReceiveRawWithTimeout(ctx, 50*time.Millisecond)

			require.ErrorContains(t, err, tc.wantErr)
			if tc.cancel {
				require.ErrorIs(t, err, context.Canceled)
			}
			for _, e := range logs.Entries() {
				assert.Contains(t, e, " DEBU ", "only Debug lines expected")
			}
		})
	}
}
