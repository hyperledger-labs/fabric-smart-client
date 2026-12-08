/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pagination

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewPage returns the page holding results, read with pagination. It panics for a
// pagination built outside this package.
func NewPage[V any](results iterators.Iterator[*V], pagination driver.Pagination) (*driver.PageIterator[*V], error) {
	switch pagination.(type) {
	case *offset, *empty, *none:
		return &driver.PageIterator[*V]{Items: results, Pagination: pagination}, nil
	default:
		panic("Unsupported pagination type")
	}
}
