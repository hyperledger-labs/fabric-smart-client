/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

func TestReadAllPointers(t *testing.T) {
	t.Parallel()

	items := ptrs(1, 2, 3)
	got, err := iterators.ReadAllPointers(iterators.Slice(items))
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, items, got)
}

func TestReadAllPointersEmpty(t *testing.T) {
	t.Parallel()

	got, err := iterators.ReadAllPointers(iterators.Slice([]*int{}))
	require.NoError(t, err)
	require.Empty(t, got)
	require.NotNil(t, got, "an empty read returns an allocated slice, not nil")
}

func TestReadAllPointersError(t *testing.T) {
	t.Parallel()

	it := newFailing(ptrs(1, 2, 3), 1)
	got, err := iterators.ReadAllPointers[int](it)
	require.ErrorIs(t, err, errAt)
	require.Nil(t, got)
	require.True(t, it.closed, "the iterator is closed even when reading fails")
}

func TestReadAllValues(t *testing.T) {
	t.Parallel()

	got, err := iterators.ReadAllValues(iterators.Slice(ptrs("a", "b")))
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, got)
}

func TestReadAllValuesError(t *testing.T) {
	t.Parallel()

	got, err := iterators.ReadAllValues[int](newFailing(ptrs(1, 2), 0))
	require.ErrorIs(t, err, errAt)
	require.Nil(t, got)
}

func TestReadFirst(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		items    []int
		limit    int
		expected []int
	}{
		{name: "fewer than limit", items: []int{1, 2}, limit: 5, expected: []int{1, 2}},
		{name: "exactly limit", items: []int{1, 2, 3}, limit: 3, expected: []int{1, 2, 3}},
		{name: "more than limit", items: []int{1, 2, 3, 4}, limit: 2, expected: []int{1, 2}},
		{name: "limit one", items: []int{7, 8}, limit: 1, expected: []int{7}},
		{name: "limit zero", items: []int{1, 2}, limit: 0, expected: []int{}},
		{name: "negative limit", items: []int{1, 2}, limit: -1, expected: []int{}},
		{name: "empty source", items: []int{}, limit: 3, expected: []int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := iterators.ReadFirst(iterators.Slice(ptrs(tc.items...)), tc.limit)
			require.NoError(t, err)
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestReadFirstError(t *testing.T) {
	t.Parallel()

	got, err := iterators.ReadFirst[int](newFailing(ptrs(1, 2, 3), 1), 3)
	require.ErrorIs(t, err, errAt)
	require.Nil(t, got)
}

// TestReadFirstStopsEarly pins that ReadFirst stops pulling once the limit is
// reached, rather than reading one element past it.
func TestReadFirstStopsEarly(t *testing.T) {
	t.Parallel()

	it := newInfallible(ptrs(1, 2, 3, 4))
	got, err := iterators.ReadFirst[int](it, 2)
	require.NoError(t, err)
	require.Equal(t, []int{1, 2}, got)
	// An extra read would also drop any error it produced: the read that ends
	// the loop has nowhere to report one.
	require.Equal(t, 2, it.calls, "no element is read past the limit")
}

// TestReadFirstNonPositiveLimitReadsNothing pins that a limit of zero or less
// leaves the source untouched.
func TestReadFirstNonPositiveLimitReadsNothing(t *testing.T) {
	t.Parallel()

	for _, limit := range []int{0, -1} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			t.Parallel()

			it := newInfallible(ptrs(1, 2))
			got, err := iterators.ReadFirst[int](it, limit)
			require.NoError(t, err)
			require.Empty(t, got)
			require.Zero(t, it.calls, "the source is never read")
			require.True(t, it.closed, "the iterator is still closed")
		})
	}
}

func TestGetUnique(t *testing.T) {
	t.Parallel()

	got, err := iterators.GetUnique(iterators.Slice([]int{42}))
	require.NoError(t, err)
	require.Equal(t, 42, got)
}

// TestGetUniqueDoesNotEnforceUniqueness records that GetUnique returns the first
// element without verifying there is only one, despite the name.
func TestGetUniqueDoesNotEnforceUniqueness(t *testing.T) {
	t.Parallel()

	got, err := iterators.GetUnique(iterators.Slice([]int{1, 2, 3}))
	require.NoError(t, err)
	require.Equal(t, 1, got, "GetUnique returns the head; it does not assert a single element")
}

func TestGetUniqueEmpty(t *testing.T) {
	t.Parallel()

	got, err := iterators.GetUnique(iterators.Slice([]*int{}))
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestGetUniqueError(t *testing.T) {
	t.Parallel()

	_, err := iterators.GetUnique[*int](newFailing(ptrs(1), 0))
	require.ErrorIs(t, err, errAt)
}

func TestForEach(t *testing.T) {
	t.Parallel()

	seen := make([]int, 0)
	err := iterators.ForEach(iterators.Slice(ptrs(1, 2, 3)), func(v *int) error {
		seen = append(seen, *v)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []int{1, 2, 3}, seen, "elements are visited in order")
}

func TestForEachEmpty(t *testing.T) {
	t.Parallel()

	calls := 0
	err := iterators.ForEach(iterators.Slice([]*int{}), func(*int) error {
		calls++
		return nil
	})
	require.NoError(t, err)
	require.Zero(t, calls)
}

// TestForEachConsumerErrorShortCircuits asserts iteration stops at the failing
// element rather than visiting the rest.
func TestForEachConsumerErrorShortCircuits(t *testing.T) {
	t.Parallel()

	consumeErr := errors.New("consumer rejected")
	seen := make([]int, 0)
	err := iterators.ForEach(iterators.Slice(ptrs(1, 2, 3)), func(v *int) error {
		seen = append(seen, *v)
		if *v == 2 {
			return consumeErr
		}
		return nil
	})
	require.ErrorIs(t, err, consumeErr)
	require.Equal(t, []int{1, 2}, seen, "the third element is never consumed")
}

func TestForEachIteratorError(t *testing.T) {
	t.Parallel()

	it := newFailing(ptrs(1, 2), 1)
	calls := 0
	err := iterators.ForEach[int](it, func(*int) error {
		calls++
		return nil
	})
	require.ErrorIs(t, err, errAt)
	require.Equal(t, 1, calls)
	require.True(t, it.closed)
}

// sumReducer adds the elements to initial, and fails on the element failOn
// when failOn is not zero.
type sumReducer struct {
	initial, failOn int
}

var errReduce = errors.New("cannot reduce")

func (r sumReducer) Produce() int { return r.initial }

func (r sumReducer) Reduce(acc int, v *int) (int, error) {
	if r.failOn != 0 && *v == r.failOn {
		return 0, errReduce
	}
	return acc + *v, nil
}

func TestReduce(t *testing.T) {
	t.Parallel()

	sum, err := iterators.Reduce[int, int](iterators.Slice(ptrs(1, 2, 3, 4)), sumReducer{})
	require.NoError(t, err)
	require.Equal(t, 10, sum)
}

func TestReduceEmptyReturnsProduce(t *testing.T) {
	t.Parallel()

	sum, err := iterators.Reduce[int, int](iterators.Slice([]*int{}), sumReducer{initial: 99})
	require.NoError(t, err)
	require.Equal(t, 99, sum, "an empty iterator yields the produced value untouched")
}

// TestReduceErrorReturnsZero pins the contract that a reduce failure discards
// the accumulator rather than returning it partially built.
func TestReduceErrorReturnsZero(t *testing.T) {
	t.Parallel()

	it := newInfallible(ptrs(1, 2, 3))
	sum, err := iterators.Reduce[int, int](it, sumReducer{initial: 100, failOn: 2})
	require.ErrorIs(t, err, errReduce)
	require.Zero(t, sum, "the partially accumulated value is discarded on error")
	require.True(t, it.closed)
}

func TestReduceIteratorError(t *testing.T) {
	t.Parallel()

	it := newFailing(ptrs(1, 2), 1)
	sum, err := iterators.Reduce[int, int](it, sumReducer{initial: 5})
	require.ErrorIs(t, err, errAt)
	require.Zero(t, sum)
	require.True(t, it.closed)
}
