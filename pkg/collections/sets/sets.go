/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sets provides mutable sets of unique comparable values, with membership
// checks, set difference, and conversion to slices. Sets are not safe for
// concurrent use.
package sets

import (
	"fmt"
	"maps"
	"slices"
)

// Set is a collection of unique comparable items. Build one with [New]: the
// zero value is a nil map, and Add on it panics. Its methods have value
// receivers and share the underlying map, so a copy of a Set sees the same
// items. It is not safe for concurrent use.
type Set[V comparable] map[V]struct{}

// New creates a [Set] containing the given items, deduplicated.
func New[V comparable](items ...V) Set[V] {
	s := make(Set[V], len(items))
	s.Add(items...)
	return s
}

// Add adds an element to the set
func (s Set[V]) Add(vs ...V) {
	for _, v := range vs {
		s[v] = struct{}{}
	}
}

// Remove removes an element from the set
func (s Set[V]) Remove(vs ...V) {
	for _, v := range vs {
		delete(s, v)
	}
}

// Contains returns true if the passed element is contained in the set
func (s Set[V]) Contains(v V) bool {
	_, ok := s[v]
	return ok
}

// Minus returns a new set with the elements of the set that are not contained
// in the input set.
func (s Set[V]) Minus(other Set[V]) Set[V] {
	difference := New[V]()
	for k := range s {
		if !other.Contains(k) {
			difference.Add(k)
		}
	}
	return difference
}

// ToSlice reads all set elements into a slice, in no particular order. Never
// nil, even for an empty set.
func (s Set[V]) ToSlice() []V {
	return slices.AppendSeq(make([]V, 0, len(s)), maps.Keys(s))
}

// Length returns the size of the set
func (s Set[V]) Length() int {
	return len(s)
}

// Empty returns true if the set contains no elements
func (s Set[V]) Empty() bool {
	return len(s) == 0
}

// String formats the set as its elements, in no particular order.
func (s Set[V]) String() string {
	return fmt.Sprintf("%v", s.ToSlice())
}
