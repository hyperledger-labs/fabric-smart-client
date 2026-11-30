/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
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
	handle := func(name, org string, req Request) *Reply {
		return s.handle(nil, name, org, view.Identity(name), &req)
	}

	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "general"}).err(), ErrNotOnline)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpWho}).err(), ErrNotOnline, "who needs a login, so that it brings a forgotten client back")
	require.Equal(t, []User{{Name: "charlie", Org: "org2"}}, handle("charlie", "org2", Request{Op: OpLogin}).Users)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "org1"}).err(), ErrOrgOnly)
	require.ErrorIs(t, handle("charlie", "org2", Request{Op: OpPost, Channel: "general", Text: "hi"}).err(), ErrNotMember)
	require.NoError(t, handle("charlie", "org2", Request{Op: OpJoin, Channel: "general"}).err())
	require.ErrorContains(t, handle("charlie", "org2", Request{Op: OpJoin}).err(), "channel")
	require.ErrorContains(t, handle("charlie", "org2", Request{Op: "shout"}).err(), "unknown operation")
}

// TestReplyErr checks that the refusals a client acts on keep their identity on the wire.
func TestReplyErr(t *testing.T) {
	t.Parallel()
	for _, sentinel := range []error{ErrNotOnline, ErrOrgOnly, ErrNotMember} {
		reply := errorReply(errors.Wrap(sentinel, "context"))
		require.ErrorIs(t, reply.err(), sentinel)
	}
	require.EqualError(t, errorReply(errors.New("boom")).err(), "boom")
	require.NoError(t, errorReply(nil).err())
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
