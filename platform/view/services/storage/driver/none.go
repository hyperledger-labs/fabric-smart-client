/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

type empty struct{}

// EmptyPagination returns a pagination whose page is always empty.
func EmptyPagination() Pagination {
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

// EmptyPaginationFromRaw returns the pagination of EmptyPagination; the bytes Serialize produced for it carry
// nothing to read.
func EmptyPaginationFromRaw(_ []byte) (Pagination, error) {
	return &empty{}, nil
}

type none struct{}

// NoPagination returns a pagination whose single page holds every result.
func NoPagination() Pagination {
	return &none{}
}

func (*none) Prev() (Pagination, error) {
	return EmptyPagination(), nil
}

func (*none) Next() (Pagination, error) {
	return EmptyPagination(), nil
}

func (*none) Equal(other Pagination) bool {
	_, ok := other.(*none)
	return ok
}

func (*none) Serialize() ([]byte, error) {
	return []byte{}, nil
}

// NoPaginationFromRaw returns the pagination of NoPagination; the bytes Serialize produced for it carry
// nothing to read.
func NoPaginationFromRaw(_ []byte) (Pagination, error) {
	return &none{}, nil
}
