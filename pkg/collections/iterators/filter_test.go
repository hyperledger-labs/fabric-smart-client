/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators_test

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
)

// --- Filter ---------------------------------------------------------------

func TestFilter(t *testing.T) {
	t.Parallel()

	it := iterators.Filter(iterators.Slice(ptrs(1, 2, 3, 4, 5, 6)),
		func(v *int) bool { return *v%2 == 0 })

	got, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Equal(t, []int{2, 4, 6}, got)
}

func TestFilterKeepsNothing(t *testing.T) {
	t.Parallel()

	it := iterators.Filter(iterators.Slice(ptrs(1, 3, 5)),
		func(v *int) bool { return *v%2 == 0 })

	got, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestFilterKeepsEverything(t *testing.T) {
	t.Parallel()

	it := iterators.Filter(iterators.Slice(ptrs(1, 2)), func(*int) bool { return true })

	got, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2}, got)
}

func TestFilterEmptySource(t *testing.T) {
	t.Parallel()

	it := iterators.Filter(iterators.Slice([]*int{}), func(*int) bool { return true })

	got, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Empty(t, got)
}

// TestFilterLeadingRejections checks that several consecutive rejected elements
// do not lose the first accepted one.
func TestFilterLeadingRejections(t *testing.T) {
	t.Parallel()

	it := iterators.Filter(iterators.Slice(ptrs(1, 1, 1, 1, 2)),
		func(v *int) bool { return *v == 2 })

	got, err := iterators.ReadAllValues(it)
	require.NoError(t, err)
	require.Equal(t, []int{2}, got)
}

// TestFilterRejectionsKeepStackDepth checks that skipping rejected elements
// does not grow the stack, so a long run of them cannot overflow it.
func TestFilterRejectionsKeepStackDepth(t *testing.T) {
	t.Parallel()

	v := 1
	src := make([]*int, 1000)
	for i := range src {
		src[i] = &v
	}
	var depths []int
	pcs := make([]uintptr, 4096)
	it := iterators.Filter(iterators.Slice(src), func(*int) bool {
		depths = append(depths, runtime.Callers(0, pcs))
		return false
	})

	got, err := it.Next()
	require.NoError(t, err)
	require.Nil(t, got)
	require.Len(t, depths, len(src))
	require.Equal(t, depths[0], depths[len(depths)-1])
}

func TestFilterPropagatesError(t *testing.T) {
	t.Parallel()

	it := iterators.Filter[int](newFailing(ptrs(1, 2), 0), func(*int) bool { return true })

	_, err := it.Next()
	require.ErrorIs(t, err, errAt)
}

// TestFilterErrorAfterRejection checks the error still surfaces when it happens
// while skipping rejected elements.
func TestFilterErrorAfterRejection(t *testing.T) {
	t.Parallel()

	it := iterators.Filter[int](newFailing(ptrs(1, 2), 1), func(v *int) bool { return *v != 1 })

	_, err := it.Next()
	require.ErrorIs(t, err, errAt)
}
