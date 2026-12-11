/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import "slices"

type Namespaces []string

func (n Namespaces) Count() int {
	return len(n)
}

func (n Namespaces) Match(keys Namespaces) bool {
	if len(n) != len(keys) {
		return false
	}
	for _, id := range n {
		found := slices.Contains(keys, id)
		if !found {
			return false
		}
	}

	return true
}

func (n Namespaces) Filter(f func(k string) bool) Namespaces {
	var filtered Namespaces
	for _, output := range n {
		if f(output) {
			filtered = append(filtered, output)
		}
	}
	return filtered
}

// At returns the namespace at the passed position, or the empty string if it is
// out of range.
func (n Namespaces) At(i int) string {
	if i < 0 || i >= len(n) {
		return ""
	}
	return n[i] //nolint:gosec // G602: i is bounds-checked against len(n) directly above
}
