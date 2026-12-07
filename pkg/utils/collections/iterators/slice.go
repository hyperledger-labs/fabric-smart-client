/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

type slice[T any] struct {
	i     int
	items []T
}

// Slice returns an [Iterator] over the elements of items, in order. Past the
// last element, and after Close, Next returns the zero value of T and a nil
// error.
func Slice[T any](items []T) Iterator[T] { return &slice[T]{items: items} }

func (it *slice[T]) Next() (T, error) {
	if it.i >= len(it.items) {
		var zero T
		return zero, nil
	}
	item := it.items[it.i]
	it.i++
	return item, nil
}

func (it *slice[T]) Close() {
	it.items = nil
}
