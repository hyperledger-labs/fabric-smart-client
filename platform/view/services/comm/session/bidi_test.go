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

func TestNewLocalBidirectionalChannel(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("contextID")
	require.NoError(t, err)
	require.NotNil(t, ch)
	require.NotNil(t, ch.LeftSession())
	require.NotNil(t, ch.RightSession())
}

func TestLocalBidirectionalChannel_SendReceive(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	payload := []byte("hello")
	require.NoError(t, ch.LeftSession().Send(t.Context(), payload))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.NotNil(c, msg)
			assert.Equal(c, payload, msg.Payload)
			assert.EqualValues(c, view.OK, msg.Status)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestLocalBidirectionalChannel_BidirectionalCommunication(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	right := ch.RightSession()
	require.NoError(t, left.Send(t.Context(), []byte("from left")))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-right.Receive():
			assert.Equal(c, []byte("from left"), msg.Payload)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, right.Send(t.Context(), []byte("from right")))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-left.Receive():
			assert.Equal(c, []byte("from right"), msg.Payload)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestLocalBidirectionalChannel_SendError(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	errPayload := []byte("something went wrong")
	require.NoError(t, ch.LeftSession().SendError(t.Context(), errPayload))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.EqualValues(c, view.ERROR, msg.Status)
			assert.Equal(c, errPayload, msg.Payload)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestLocalBidirectionalChannel_CloseReceive(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	left.Close()
	recv := left.Receive()
	require.NotNil(t, recv)
	_, ok := <-recv
	require.False(t, ok, "a closed session's receive channel must be closed")
}

// Every wait helper reports a closed in-process session as ErrClosed, right away.
func TestLocalBidirectionalChannel_WaitOnClosed(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	left.Close()

	_, err = ReadMessage(t.Context(), left, time.Minute)
	require.ErrorIs(t, err, ErrClosed)
	_, _, err = ReadFirstMessage(&mockContext{s: left})
	require.ErrorIs(t, err, ErrClosed)
	_, err = newJSONSession(left).ReceiveRawWithTimeout(t.Context(), time.Minute)
	require.ErrorIs(t, err, ErrClosed)
}

func TestLocalBidirectionalChannel_SendAfterClose(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	left.Close()
	err = left.Send(t.Context(), []byte("data"))
	require.ErrorIs(t, err, ErrClosed)
}

func TestLocalBidirectionalChannel_SendErrorAfterClose(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	left.Close()
	err = left.SendError(t.Context(), []byte("data"))
	require.ErrorIs(t, err, ErrClosed)
}

func TestLocalBidirectionalChannel_Info(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()
	info := left.Info()
	require.False(t, info.Closed)
	require.Empty(t, info.RemoteEndpoint)
	require.Nil(t, info.RemotePKID)
	left.Close()
	require.True(t, left.Info().Closed)
}

func TestLocalBidirectionalChannel_SendWithContext(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	payload := []byte("with context")
	require.NoError(t, ch.LeftSession().Send(t.Context(), payload))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		select {
		case msg := <-ch.RightSession().Receive():
			assert.Equal(c, payload, msg.Payload)
		default:
			assert.Fail(c, "no message received yet")
		}
	}, time.Second, 10*time.Millisecond)
}

func TestLocalBidirectionalChannel_SendWithCancelledContext(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = ch.LeftSession().Send(ctx, []byte("data"))
	require.Error(t, err)
}

// Close ends a read that is already waiting on the session.
func TestLocalBidirectionalChannel_CloseWakesReader(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()

	done := make(chan error, 1)
	go func() {
		_, err := ReadMessage(t.Context(), left, time.Minute)
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	left.Close()

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrClosed)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the read waited for its timeout instead of ending on Close")
	}
}

// Closing one end fails the other end's sends to it, including one waiting for buffer room,
// and leaves the other direction open.
func TestLocalBidirectionalChannel_CloseFailsPeerSend(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left, right := ch.LeftSession(), ch.RightSession()

	for i := range 10 {
		require.NoError(t, left.Send(t.Context(), []byte{byte(i)}))
	}
	require.NoError(t, right.Send(t.Context(), []byte("before close")))
	done := make(chan error, 1)
	go func() { done <- left.Send(t.Context(), []byte("blocked")) }()
	time.Sleep(10 * time.Millisecond)
	right.Close()

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrClosed)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the send stayed blocked after the other end closed")
	}
	require.ErrorIs(t, left.SendError(t.Context(), []byte("after close")), ErrClosed)
	require.False(t, left.Info().Closed)

	msg, err := ReadMessage(t.Context(), left, time.Second)
	require.NoError(t, err)
	require.Equal(t, []byte("before close"), msg)
}

// Close ends the session's own send that is waiting for buffer room.
func TestLocalBidirectionalChannel_CloseFailsOwnSend(t *testing.T) {
	t.Parallel()
	ch, err := NewLocalBidirectionalChannel("ctx")
	require.NoError(t, err)
	left := ch.LeftSession()

	for i := range 10 {
		require.NoError(t, left.Send(t.Context(), []byte{byte(i)}))
	}
	done := make(chan error, 1)
	go func() { done <- left.Send(t.Context(), []byte("blocked")) }()
	time.Sleep(10 * time.Millisecond)
	left.Close()

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrClosed)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the send stayed blocked after its session closed")
	}
}
