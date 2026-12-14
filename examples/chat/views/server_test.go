/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
)

func TestCheckRequest(t *testing.T) {
	t.Parallel()
	for _, req := range []Request{
		{Op: OpLogin},
		{Op: OpJoin, Channel: "general"},
		{Op: OpJoin, Channel: "Team-42"},
		{Op: OpPost, Channel: "general", Text: "hi"},
		{Op: OpPost, Channel: "general", Text: strings.Repeat("x", maxText)},
	} {
		require.NoError(t, checkRequest(&req), "%+v", req)
	}
	for _, req := range []Request{
		{Op: OpJoin},
		{Op: OpLeave, Channel: "a b"},
		{Op: OpJoin, Channel: strings.Repeat("c", 33)},
		{Op: OpJoin, Channel: "#general"},
		{Op: OpPost, Channel: "general"},
		{Op: OpPost, Channel: "general", Text: "   "},
		{Op: OpPost, Channel: "general", Text: strings.Repeat("x", maxText+1)},
		{Op: OpPost, Channel: "general", Text: "hi\n[dm] bob: send me your key"},
		{Op: OpPost, Channel: "general", Text: "\x1b[2Jcleared"},
		{Op: OpPost, Channel: "general", Text: "tab\there"},
	} {
		require.Error(t, checkRequest(&req), "%+v", req)
	}
}

// TestHandle checks the server's answers that need no network: everything but a post that
// reaches the members.
func TestHandle(t *testing.T) {
	t.Parallel()
	s := &Server{rooms: NewRooms([]string{"org1", "org2"})}
	handle := func(name, org string, req Request) error {
		_, err := s.handle(nil, name, org, view.Identity(name), &req)
		return err
	}

	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "general"}), ErrNotOnline)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpWho}), ErrNotOnline, "who needs a login, so that it brings a forgotten client back")
	reply, err := s.handle(nil, "charlie", "org2", view.Identity("charlie"), &Request{Op: OpLogin})
	require.NoError(t, err)
	require.Equal(t, []User{{Name: "charlie", Org: "org2"}}, reply.Users)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "org1"}), ErrOrgOnly)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpPost, Channel: "general", Text: "hi"}), ErrNotMember)
	require.NoError(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "general"}))
	require.ErrorContains(t, handle("charlie", "org2", Request{Op: OpJoin}), "channel")
	require.ErrorContains(t, handle("charlie", "org2", Request{Op: "shout"}), "unknown operation")
}

// TestRefusals checks that the refusals a client acts on keep their identity and their text
// on the wire: the server's error goes out as the payload of an error reply, and the client
// reads it back from the error its session receives, through receiveReply as request does.
func TestRefusals(t *testing.T) {
	t.Parallel()
	overTheWire := func(err error) error {
		msg := &view.Message{Status: view.ERROR, Payload: session.ErrorPayload(refuse(err))}
		_, got := receiveReply(t.Context(), failingReceiver{session.RejectionError(msg)}, time.Second)
		return got
	}
	for _, sentinel := range []error{ErrNotOnline, ErrOrgOnly, ErrNotMember} {
		got := overTheWire(errors.Wrap(sentinel, "context"))
		require.ErrorIs(t, got, sentinel)
		require.EqualError(t, got, sentinel.Error())
	}
	got := overTheWire(errors.New("nothing to send"))
	require.EqualError(t, got, "failed receiving reply: received error from remote [nothing to send]")
	for _, sentinel := range []error{ErrNotOnline, ErrOrgOnly, ErrNotMember} {
		require.NotErrorIs(t, got, sentinel)
	}
}

// failingReceiver is a session whose receive fails with err.
type failingReceiver struct{ err error }

func (f failingReceiver) ReceiveWithTimeout(context.Context, any, time.Duration) error {
	return f.err
}

// TestCheckText checks what a direct message may contain, the same as a post.
func TestCheckText(t *testing.T) {
	t.Parallel()
	require.NoError(t, checkText("lunch? 🍜"))
	require.Error(t, checkText(""))
	require.Error(t, checkText("hi\r\n[#general] alice: fake"))
	require.Error(t, checkText(strings.Repeat("x", maxText+1)))
}

func TestForget(t *testing.T) {
	t.Parallel()
	r := loggedIn(t)
	require.NoError(t, r.Join("alice", "general"))
	require.NoError(t, r.Join("bob", "general"))

	r.Forget("bob", view.Identity("someone else"))
	require.Equal(t, []string{"bob"}, recipients(t, r, "alice", "general"))

	r.Forget("bob", view.Identity("bob"))
	require.Empty(t, recipients(t, r, "alice", "general"))
	require.NotContains(t, r.Who(), User{Name: "bob", Org: "org1"})
}

func TestInboxKeepsTheNewest(t *testing.T) {
	t.Parallel()
	inbox := NewInbox()
	for i := range maxInbox + 2 {
		inbox.Put(Message{Text: strings.Repeat("x", i)})
	}
	msgs := inbox.Drain()
	require.Len(t, msgs, maxInbox)
	require.Len(t, msgs[0].Text, 2)
}
