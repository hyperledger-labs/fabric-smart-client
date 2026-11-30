/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/examples/chat/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// TestCallRefusesWhenQueueFull checks that queueing a call never blocks the event loop: with
// the worker stuck, a full queue refuses the line instead.
func TestCallRefusesWhenQueueFull(t *testing.T) {
	t.Parallel()
	m := &model{jobs: make(chan job, 1)}
	require.Nil(t, m.call(&views.Call{Op: views.OpWho}, nil), "a queued call reports later")

	done := make(chan any)
	go func() { done <- m.call(&views.Call{Op: views.OpWho}, nil) }()
	select {
	case cmd := <-done:
		require.NotNil(t, cmd)
		msg, ok := cmd.(tea.Cmd)().(errMsg)
		require.True(t, ok)
		require.ErrorContains(t, msg.err, "too many")
	case <-time.After(time.Second):
		t.Fatal("call blocked on a full queue")
	}
}

func TestForgotten(t *testing.T) {
	t.Parallel()
	joined := []string{"general"}
	post := func(channel string) *views.Call { return &views.Call{Op: views.OpPost, Channel: channel, Text: "hi"} }
	wrapped := func(err error) error { return errors.Wrap(err, "failed running view") }

	require.True(t, forgotten(wrapped(views.ErrNotOnline), post("general"), joined))
	require.True(t, forgotten(wrapped(views.ErrNotMember), post("general"), joined))
	require.False(t, forgotten(wrapped(views.ErrNotMember), post("typo"), joined), "a channel never joined")
	require.False(t, forgotten(wrapped(views.ErrOrgOnly), post("general"), joined))
	require.False(t, forgotten(nil, post("general"), joined))
	require.False(t, forgotten(wrapped(views.ErrNotMember), &views.DM{To: "bob"}, joined))
}
