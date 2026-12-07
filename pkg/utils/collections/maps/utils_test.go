/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package maps

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInverse(t *testing.T) {
	t.Parallel()

	input := map[string]int{"alice": 1, "bob": 2}

	require.Equal(t, map[int]string{1: "alice", 2: "bob"}, Inverse(input))
}

func TestKeys(t *testing.T) {
	t.Parallel()

	input := map[string]int{"alice": 1, "bob": 2}

	require.ElementsMatch(t, []string{"alice", "bob"}, Keys(input))
}

func TestValues(t *testing.T) {
	t.Parallel()

	input := map[string]int{"alice": 1, "bob": 2}

	require.ElementsMatch(t, []int{1, 2}, Values(input))
}

// TestKeysEmptyMapReturnsNonNil pins that Keys never returns nil, even for an
// empty or nil map: callers that marshal the result (e.g. to JSON) need "[]",
// not "null".
func TestKeysEmptyMapReturnsNonNil(t *testing.T) {
	t.Parallel()

	require.NotNil(t, Keys(map[string]int{}))
	require.NotNil(t, Keys[string, int](nil))
}

// TestValuesEmptyMapReturnsNonNil is TestKeysEmptyMapReturnsNonNil for Values.
func TestValuesEmptyMapReturnsNonNil(t *testing.T) {
	t.Parallel()

	require.NotNil(t, Values(map[string]int{}))
	require.NotNil(t, Values[string, int](nil))
}

func TestSubMap(t *testing.T) {
	t.Parallel()

	found, missing := SubMap(map[string]int{"alice": 1, "bob": 2}, "bob", "carol")

	require.Equal(t, map[string]int{"bob": 2}, found)
	require.Equal(t, []string{"carol"}, missing)
}

func TestRepeatValue(t *testing.T) {
	t.Parallel()

	require.Equal(t, map[string]bool{"alice": true, "bob": true}, RepeatValue([]string{"alice", "bob"}, true))
}
