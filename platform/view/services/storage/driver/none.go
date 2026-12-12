/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

type empty struct{}

// NewEmptyPagination returns a pagination whose page is always empty.
func NewEmptyPagination() Pagination {
	return &empty{}
}

func (p *empty) Prev() (Pagination, error) {
	return p, nil
}

func (*empty) Next() (Pagination, error) {
	return &empty{}, nil
}

func (*empty) Equal(other Pagination) bool {
	_, ok := other.(*empty)
	return ok
}

func (*empty) Serialize() ([]byte, error) {
	return []byte{}, nil
}

// EmptyPaginationFromRaw returns the pagination NewEmptyPagination returns; the bytes its
// Serialize produced carry nothing to read.
func EmptyPaginationFromRaw(_ []byte) (Pagination, error) {
	return &empty{}, nil
}

type none struct{}

// NewNoPagination returns a pagination whose single page holds every result.
func NewNoPagination() Pagination {
	return &none{}
}

func (*none) Prev() (Pagination, error) {
	return NewEmptyPagination(), nil
}

func (*none) Next() (Pagination, error) {
	return NewEmptyPagination(), nil
}

func (*none) Equal(other Pagination) bool {
	_, ok := other.(*none)
	return ok
}

func (*none) Serialize() ([]byte, error) {
	return []byte{}, nil
}

// NoPaginationFromRaw returns the pagination NewNoPagination returns; the bytes its Serialize
// produced carry nothing to read.
func NoPaginationFromRaw(_ []byte) (Pagination, error) {
	return &none{}, nil
}
