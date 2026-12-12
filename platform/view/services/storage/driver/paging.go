/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import "github.com/hyperledger-labs/fabric-smart-client/pkg/errors"

// windowed is implemented by every pagination in this package.
type windowed interface {
	window() (limit *int, offset int)
}

// PageWindow returns the LIMIT and OFFSET a SQL query needs to read the page p: a nil
// limit means no LIMIT. A nil p and NewNoPagination select every row; NewEmptyPagination selects none.
//
// It returns an error for a [Pagination] implemented outside this package, because
// such a pagination carries no window.
func PageWindow(p Pagination) (limit *int, offset int, err error) {
	if p == nil {
		return nil, 0, nil
	}
	w, ok := p.(windowed)
	if !ok {
		return nil, 0, errors.Errorf("invalid pagination option %+v", p)
	}
	limit, offset = w.window()
	return limit, offset, nil
}

func (*none) window() (limit *int, offset int) {
	return nil, 0
}

func (*empty) window() (limit *int, offset int) {
	// LIMIT 0: an empty pagination returns no rows, rather than every row.
	return new(0), 0
}

func (p *offset) window() (limit *int, offset int) {
	return new(p.PageSize), p.Offset
}
