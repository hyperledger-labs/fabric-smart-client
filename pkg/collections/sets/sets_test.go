/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sets

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewContainsAndLength(t *testing.T) {
	t.Parallel()

	s := New("alice", "bob")

	require.True(t, s.Contains("alice"))
	require.Equal(t, 2, s.Length())
}

func TestEmpty(t *testing.T) {
	t.Parallel()

	require.True(t, New[string]().Empty())
	require.False(t, New("alice").Empty())
}

func TestAdd(t *testing.T) {
	t.Parallel()

	s := New("alice", "bob")
	s.Add("carol", "alice")

	require.True(t, s.Contains("carol"))
	require.Equal(t, 3, s.Length())
}

func TestRemove(t *testing.T) {
	t.Parallel()

	s := New("alice", "bob", "carol")
	s.Remove("bob")

	require.False(t, s.Contains("bob"))
	require.ElementsMatch(t, []string{"alice", "carol"}, s.ToSlice())
}

func TestMinus(t *testing.T) {
	t.Parallel()

	diff := New("alice", "bob", "carol").Minus(New("bob"))
	require.ElementsMatch(t, []string{"alice", "carol"}, diff.ToSlice())
}

func TestString(t *testing.T) {
	t.Parallel()

	// a single element sidesteps the set's unordered iteration, keeping the
	// expected string deterministic
	s := New("alice")
	require.Equal(t, "[alice]", fmt.Sprintf("%v", s))
}

func TestNewAndMakeBehaveTheSame(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]Set[int]{"New": New[int](), "make": make(Set[int])} {
		s.Add(1, 2, 3)
		s.Remove(2)
		require.True(t, s.Contains(1), name)
		require.False(t, s.Contains(2), name)
		require.Equal(t, 2, s.Length(), name)
		require.ElementsMatch(t, []int{1, 3}, s.ToSlice(), name)
		require.Equal(t, []int{3}, s.Minus(New(1)).ToSlice(), name)
	}
}
