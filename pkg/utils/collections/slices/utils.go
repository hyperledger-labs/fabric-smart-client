/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package slices provides generic helpers for removing elements, intersecting
// slices, and repeating values.
package slices

import (
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
)

// Remove removes the first occurrence of the input item from the input slice
func Remove[T comparable](items []T, toRemove T) ([]T, bool) {
	i := slices.Index(items, toRemove)
	if i < 0 {
		return items, false
	}
	return slices.Delete(items, i, i+1), true
}

// Intersection returns a slice that contains all elements that are contained in both slices
func Intersection[V comparable](a, b []V) []V {
	aSet := sets.New(a...)
	var res []V
	for _, k := range b {
		if aSet.Contains(k) {
			res = append(res, k)
		}
	}
	return res
}

// Repeat returns a slice with the same element repeated {{times}} times
func Repeat[T any](item T, times int) []T {
	return slices.Repeat([]T{item}, times)
}
