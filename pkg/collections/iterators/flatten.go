/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package iterators

import (
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// FlattenValues returns a lazy [Iterator] over pointers to the elements of the
// slices that transformer derives from the elements of iterator. Closing the
// returned [Iterator] closes iterator.
//
// The iteration ends at the first zero value of A that iterator returns, so a
// zero element, such as a 0 or a nil pointer, ends it too. An element for
// which transformer returns an empty slice contributes no elements. Once
// exhausted, Next returns nil and a nil error.
func FlattenValues[A, B any](iterator Iterator[A], transformer Transformer[A, []B]) Iterator[*B] {
	return &flattenedValues[A, B]{Iterator: iterator, transformer: transformer, remaining: []B{}}
}

type flattenedValues[A any, B any] struct {
	Iterator[A]
	transformer func(A) ([]B, error)
	remaining   []B
}

//nolint:revive // confusing-naming: flattenedValues and mapped both implement the exported Iterator interface; renaming Next is an API break; see follow-up
func (it *flattenedValues[A, B]) Next() (*B, error) {
	if len(it.remaining) > 0 {
		n := it.remaining[0]
		it.remaining = it.remaining[1:]
		return &n, nil
	}
	for {
		next, err := it.Iterator.Next()
		if err != nil {
			return nil, errors.Wrap(err, "failed fetching")
		}
		// Taking the address keeps a nil interface value from reaching
		// reflect.ValueOf as an invalid Value.
		if reflect.ValueOf(&next).Elem().IsZero() {
			return nil, nil
		}
		transformed, err := it.transformer(next)
		if err != nil {
			return nil, errors.Wrap(err, "failed transforming")
		}
		if len(transformed) > 0 {
			it.remaining = transformed[1:]
			return &transformed[0], nil
		}
	}
}
