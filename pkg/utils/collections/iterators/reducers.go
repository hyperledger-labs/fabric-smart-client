/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

import "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"

// ToSet returns a [Reducer] that collects the elements of an [Iterator] into
// a [sets.Set], dropping duplicates.
func ToSet[V comparable]() Reducer[*V, sets.Set[V]] { return &setReducer[V]{} }

type setReducer[V comparable] struct{}

//nolint:revive // confusing-naming: setReducer implements the exported Reducer interface, and package func Reduce shares the name; renaming Produce is an API break; see follow-up
func (*setReducer[V]) Produce() sets.Set[V] { return sets.New[V]() }

//nolint:revive // confusing-naming: setReducer implements the exported Reducer interface, and package func Reduce shares the name; renaming Reduce is an API break; see follow-up
func (*setReducer[V]) Reduce(s sets.Set[V], v *V) (sets.Set[V], error) {
	s.Add(*v)
	return s, nil
}
