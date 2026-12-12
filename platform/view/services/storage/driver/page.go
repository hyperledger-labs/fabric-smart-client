/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// NewPageIterator returns the page holding results, read with pagination. It returns an
// error for a pagination built outside this package.
func NewPageIterator[V any](results iterators.Iterator[*V], pagination Pagination) (*PageIterator[*V], error) {
	switch pagination.(type) {
	case *offset, *empty, *none:
		return &PageIterator[*V]{Items: results, Pagination: pagination}, nil
	default:
		return nil, errors.Errorf("unsupported pagination type [%T]", pagination)
	}
}
