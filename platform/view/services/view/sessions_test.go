/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type simpleSession struct {
	view.Session
	id     string
	closed bool
}

func (s *simpleSession) Info() view.SessionInfo {
	return view.SessionInfo{ID: s.id, Closed: s.closed}
}

func TestSessions(t *testing.T) {
	t.Parallel()
	s := newSessions()
	party := view.Identity("alice")
	sess := &simpleSession{id: "s1"}

	s.Put("v1", party, sess)
	require.Equal(t, sess, s.Get("v1", party))

	s.Delete("v1", party)
	require.Nil(t, s.Get("v1", party))

	s.PutDefault(party, sess)
	require.Equal(t, sess, s.Get("", party))

	require.Equal(t, []view.Session{sess}, s.Reset())
	require.Empty(t, s.Reset())
}

// resolver returns a candidate resolver for GetFirstOpen that yields party, or
// err if set, and counts its calls in calls.
func resolver(party view.Identity, err error, calls *int) func() (view.Identity, error) {
	return func() (view.Identity, error) {
		*calls++
		return party, err
	}
}

func TestSessionsGetFirstOpen(t *testing.T) {
	t.Parallel()
	alice, bob := view.Identity("alice"), view.Identity("bob")

	t.Run("open session stops the resolution", func(t *testing.T) {
		t.Parallel()
		s := newSessions()
		sess := &simpleSession{id: "s1"}
		s.Put("v1", alice, sess)
		var first, second int

		got, target := s.GetFirstOpen("v1", resolver(alice, nil, &first), resolver(bob, nil, &second))
		require.Equal(t, sess, got)
		require.Equal(t, alice, target)
		require.Equal(t, 1, first)
		require.Zero(t, second, "a resolver after an open session must not run")
	})

	t.Run("closed session is removed and its party is the target", func(t *testing.T) {
		t.Parallel()
		s := newSessions()
		s.Put("v1", alice, &simpleSession{id: "s1", closed: true})
		s.Put("v1", bob, &simpleSession{id: "s2"})
		var second int

		got, target := s.GetFirstOpen("v1", resolver(alice, nil, new(int)), resolver(bob, nil, &second))
		require.Nil(t, got)
		require.Equal(t, alice, target)
		require.Nil(t, s.Get("v1", alice), "the closed session must be removed")
		require.Zero(t, second, "a resolver after a closed session must not run")
	})

	t.Run("failing resolver is skipped", func(t *testing.T) {
		t.Parallel()
		s := newSessions()
		sess := &simpleSession{id: "s1"}
		s.Put("v1", bob, sess)

		got, target := s.GetFirstOpen("v1", resolver(nil, errors.New("unknown"), new(int)), resolver(bob, nil, new(int)))
		require.Equal(t, sess, got)
		require.Equal(t, bob, target)
	})

	t.Run("no session targets the last resolved party", func(t *testing.T) {
		t.Parallel()
		s := newSessions()

		got, target := s.GetFirstOpen("v1", resolver(alice, nil, new(int)), resolver(bob, nil, new(int)), resolver(nil, errors.New("unknown"), new(int)))
		require.Nil(t, got)
		require.Equal(t, bob, target)
	})
}
