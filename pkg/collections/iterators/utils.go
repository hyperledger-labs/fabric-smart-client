/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

// ReadAllPointers reads the elements of it up to the first nil, which marks its
// end, and closes it. On an error it returns nil and the error.
func ReadAllPointers[T any](it Iterator[*T]) ([]*T, error) {
	defer it.Close()
	items := make([]*T, 0)
	for item, err := it.Next(); item != nil || err != nil; item, err = it.Next() {
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// ReadAllValues is [ReadAllPointers] returning the values the elements point to.
func ReadAllValues[T any](it Iterator[*T]) ([]T, error) {
	defer it.Close()
	items := make([]T, 0)
	for item, err := it.Next(); item != nil || err != nil; item, err = it.Next() {
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return items, nil
}

// ReadFirst reads at most the first limit elements of the [Iterator] and closes
// it. No element beyond limit is read, and a limit of zero or less reads none.
func ReadFirst[T any](it Iterator[*T], limit int) ([]T, error) {
	defer it.Close()
	items := make([]T, 0)
	for len(items) < limit {
		item, err := it.Next()
		if err != nil {
			return nil, err
		}
		if item == nil {
			return items, nil
		}
		items = append(items, *item)
	}
	return items, nil
}

// Reduce folds the elements of it into one result, starting from
// reducer.Produce and applying reducer.Reduce to each element in turn, and
// closes it. On an error from it or from reducer, Reduce returns the zero value
// of S, not the partial result.
//
//nolint:revive // confusing-naming: package func Reduce and the Reducer.Reduce method are both exported public API; renaming either is an API break; see follow-up
func Reduce[V, S any](it Iterator[*V], reducer Reducer[*V, S]) (S, error) {
	defer it.Close()
	var zero S
	result := reducer.Produce()
	for {
		item, err := it.Next()
		if err != nil {
			return zero, err
		}
		if item == nil {
			return result, nil
		}
		result, err = reducer.Reduce(result, item)
		if err != nil {
			return zero, err
		}
	}
}

// ForEach calls consume for each element of it, in order, up to the first nil, and
// closes it. It stops at the first error, from it or from consume, and returns that
// error.
func ForEach[V any](it Iterator[*V], consume ConsumeFunc[*V]) error {
	defer it.Close()
	for {
		item, err := it.Next()
		if err != nil {
			return err
		}
		if item == nil {
			return nil
		}
		if err := consume(item); err != nil {
			return err
		}
	}
}
