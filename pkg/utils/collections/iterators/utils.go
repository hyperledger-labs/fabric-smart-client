/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

// ReadAllPointers reads all pointer elements of an Iterator and returns them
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

// ReadAllValues reads all pointer elements of an Iterator and returns the values
// No nil elements are expected!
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

// GetUnique returns the unique element of an Iterator, when there is supposed to be only one
func GetUnique[T any](vs Iterator[T]) (T, error) {
	defer vs.Close()
	return vs.Next()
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

// ForEach executes the given ConsumeFunc for each element of the Iterator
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
