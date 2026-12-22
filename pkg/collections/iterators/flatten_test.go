/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// flattenInts flattens groups with FlattenValues, yielding one *int per element.
func flattenInts(groups [][]int) iterators.Iterator[*int] {
	return iterators.FlattenValues(iterators.Slice(groups), func(g []int) ([]int, error) { return g, nil })
}

// drainPointers reads a flattened iterator to exhaustion. Exhaustion is signalled
// by a nil item, matching what ReadAllPointers expects.
func drainPointers(tb testing.TB, it iterators.Iterator[*int]) []int {
	tb.Helper()
	out := make([]int, 0)
	for {
		item, err := it.Next()
		require.NoError(tb, err)
		if item == nil {
			return out
		}
		out = append(out, *item)
	}
}

func TestFlattenValues(t *testing.T) {
	t.Parallel()

	t.Run("several groups", func(t *testing.T) {
		t.Parallel()
		it := flattenInts([][]int{{1, 2}, {3}, {4, 5, 6}})
		require.Equal(t, []int{1, 2, 3, 4, 5, 6}, drainPointers(t, it))
	})

	t.Run("single group", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, []int{42}, drainPointers(t, flattenInts([][]int{{42}})))
	})

	t.Run("single element groups", func(t *testing.T) {
		t.Parallel()
		it := flattenInts([][]int{{1}, {2}, {3}})
		require.Equal(t, []int{1, 2, 3}, drainPointers(t, it))
	})

	t.Run("empty outer", func(t *testing.T) {
		t.Parallel()
		require.Empty(t, drainPointers(t, flattenInts([][]int{})))
	})

	t.Run("skips empty inner groups", func(t *testing.T) {
		t.Parallel()
		it := flattenInts([][]int{{}, {1, 2}, {}, {}, {3}, {}})
		require.Equal(t, []int{1, 2, 3}, drainPointers(t, it))
	})

	t.Run("only empty inner groups", func(t *testing.T) {
		t.Parallel()
		require.Empty(t, drainPointers(t, flattenInts([][]int{{}, {}})))
	})

	t.Run("underlying error", func(t *testing.T) {
		t.Parallel()
		_, err := iterators.FlattenValues(newFailing([][]int{{1}}, 0), func(g []int) ([]int, error) { return g, nil }).Next()
		require.ErrorIs(t, err, errAt)
		require.ErrorContains(t, err, "failed fetching")
	})

	t.Run("transformer error", func(t *testing.T) {
		t.Parallel()
		transformErr := errors.New("cannot transform")
		_, err := iterators.FlattenValues(iterators.Slice([][]int{{1}}), func([]int) ([]int, error) { return nil, transformErr }).Next()
		require.ErrorIs(t, err, transformErr)
		require.ErrorContains(t, err, "failed transforming")
	})

	// Next() past the end must stay stable rather than panic or report an
	// index error.
	t.Run("next after exhaustion is stable", func(t *testing.T) {
		t.Parallel()
		it := flattenInts([][]int{{1}})
		require.Equal(t, []int{1}, drainPointers(t, it))
		for range 3 {
			item, err := it.Next()
			require.NoError(t, err)
			require.Nil(t, item)
		}
	})
}

// TestFlattenValuesTransformerErrorMidStream checks the error surfaces only once
// the buffered elements of the previous group are drained, rather than as soon as
// the failing group is reached.
func TestFlattenValuesTransformerErrorMidStream(t *testing.T) {
	t.Parallel()

	transformErr := errors.New("boom on second group")
	calls := 0
	it := iterators.FlattenValues(
		iterators.Slice([][]int{{1, 2}, {3}}),
		func(g []int) ([]int, error) {
			calls++
			if calls == 2 {
				return nil, transformErr
			}
			return g, nil
		},
	)

	first, err := it.Next()
	require.NoError(t, err)
	require.Equal(t, 1, *first)

	second, err := it.Next()
	require.NoError(t, err)
	require.Equal(t, 2, *second)

	_, err = it.Next()
	require.ErrorIs(t, err, transformErr)
}

// TestFlattenValuesClosePropagates covers the embedded Iterator's Close.
func TestFlattenValuesClosePropagates(t *testing.T) {
	t.Parallel()

	rec := newCloseRecorder([][]int{{1}})
	it := iterators.FlattenValues(rec, func(g []int) ([]int, error) { return g, nil })
	it.Close()
	require.True(t, rec.closed, "Close must reach the wrapped iterator")
}

// TestFlattenValuesYieldsDistinctPointers guards against the loop-variable
// aliasing bug that would make every yielded pointer refer to the same element.
func TestFlattenValuesYieldsDistinctPointers(t *testing.T) {
	t.Parallel()

	it := iterators.FlattenValues(
		iterators.Slice([][]int{{1, 2, 3}}),
		func(g []int) ([]int, error) { return g, nil },
	)

	first, err := it.Next()
	require.NoError(t, err)
	second, err := it.Next()
	require.NoError(t, err)

	require.NotSame(t, first, second)
	require.Equal(t, 1, *first, "the first pointer still refers to the first element")
	require.Equal(t, 2, *second)
}

// TestFlattenValuesEndsOnZeroValue checks that a source over a value type ends
// on the zero value, as the [iterators.Iterator] contract says, rather than
// passing it to the transformer. ReadFirst bounds the read, so a missed end
// fails the test instead of hanging it.
func TestFlattenValuesEndsOnZeroValue(t *testing.T) {
	t.Parallel()

	t.Run("int", func(t *testing.T) {
		t.Parallel()
		it := iterators.FlattenValues(iterators.Slice([]int{1, 2}), func(i int) ([]int, error) { return []int{i, i}, nil })
		got, err := iterators.ReadFirst(it, 10)
		require.NoError(t, err)
		require.Equal(t, []int{1, 1, 2, 2}, got)
	})

	t.Run("zero element ends the iteration", func(t *testing.T) {
		t.Parallel()
		it := iterators.FlattenValues(iterators.Slice([]int{1, 0, 2}), func(i int) ([]int, error) { return []int{i}, nil })
		got, err := iterators.ReadFirst(it, 10)
		require.NoError(t, err)
		require.Equal(t, []int{1}, got)
	})

	t.Run("interface", func(t *testing.T) {
		t.Parallel()
		it := iterators.FlattenValues(iterators.Slice([]any{1}), func(v any) ([]any, error) { return []any{v}, nil })
		got, err := iterators.ReadFirst(it, 10)
		require.NoError(t, err)
		require.Equal(t, []any{1}, got)
	})
}
