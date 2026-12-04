/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package io

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type networkNode interface {
	NewResponderSession(sessionID, contextID, endpoint string, pkid []byte, caller view.Identity, msg *view.Message) (view.Session, error)
	Start(ctx context.Context)
	ID() string
	Address() string
}

// SessionTwoParties starts the first two nodes of network and has each send 1000 messages to
// the other on a responder session, checking that every message arrives intact. It fails on
// the first failed send or read.
func SessionTwoParties(t *testing.T, network ...networkNode) {
	t.Helper()
	ctx := t.Context()
	for _, node := range network {
		node.Start(ctx)
	}

	session01, err := network[0].NewResponderSession(
		"session_id", "context_id", network[1].Address(), []byte(network[1].ID()), nil, nil)
	require.NoError(t, err)
	defer session01.Close()
	conn01, err := NewConn(ctx, 0, session01)
	require.NoError(t, err)

	session10, err := network[1].NewResponderSession(
		"session_id", "context_id", network[0].Address(), []byte(network[0].ID()), nil, nil)
	require.NoError(t, err)
	defer session10.Close()
	conn10, err := NewConn(ctx, 1, session10)
	require.NoError(t, err)

	// The senders do not wait for the receivers, so a session must hold every unread message. A
	// session queues them in two channels of comm.DefaultIncomingMessagesBufferSize (1024) and
	// closes when both are full; under the race detector on a loaded machine a receiver can fall
	// that far behind. 1000 messages fit even into one channel.
	num := 1000
	payload1 := []byte("Message in a bottle")
	payload2 := []byte("bottle in a message")

	errCh := make(chan error, 4*num)
	var wg sync.WaitGroup
	wg.Go(func() { send(conn01, num, payload1, errCh) })
	wg.Go(func() { receive(conn10, num, payload1, errCh) })
	wg.Go(func() { send(conn10, num, payload2, errCh) })
	wg.Go(func() { receive(conn01, num, payload2, errCh) })
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	// Fail on the first error: after a failed send, a receiver waits for a message that never
	// comes, and the test would only end at the test timeout, without the error. Once all
	// goroutines are done, errCh can still hold errors, since select picks a ready case at random.
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-done:
		close(errCh)
		for err := range errCh {
			require.NoError(t, err)
		}
	}
}

func receive(session Conn, num int, payload []byte, errCh chan<- error) {
	for range num {
		msg := make([]byte, len(payload))
		n, err := session.Read(msg)
		if err != nil {
			errCh <- err
			continue
		}
		if n != len(payload) {
			errCh <- errors.Errorf("expected length %d, got %d", len(payload), n)
			continue
		}
		if !bytes.Equal(payload, msg) {
			errCh <- errors.Errorf("expected %q, got %q", payload, msg)
		}
	}
}

func send(session Conn, num int, payload []byte, errCh chan<- error) {
	for range num {
		n, err := session.Write(payload)
		if err != nil {
			errCh <- err
			continue
		}
		if n != len(payload) {
			errCh <- errors.Errorf("expected to write %d bytes, wrote %d", len(payload), n)
		}
	}
}
