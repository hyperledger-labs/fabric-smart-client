/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
)

// Pagination describe a moving page
type Pagination interface {
	// Prev returns the pagination of the previous page. The receiver is not changed.
	Prev() (Pagination, error)
	// Next returns the pagination of the next page. The receiver is not changed.
	Next() (Pagination, error)
	// Equal checks whether a given pagination struct is of the same type and with the same parameters
	Equal(Pagination) bool
	// Serialize the pagination struct into a buffer
	Serialize() ([]byte, error)
}

// PageIterator holds the items of one page and the [Pagination] that
// describes it, from which the previous and next pages are reached.
type PageIterator[R any] struct {
	// Items iterates over the results of the page.
	Items iterators.Iterator[R]
	// Pagination is the page that Items holds.
	Pagination Pagination
}
