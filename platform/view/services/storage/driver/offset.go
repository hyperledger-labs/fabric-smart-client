/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type offset struct {
	Offset   int `json:"offset"`
	PageSize int `json:"pageSize"`
}

// OffsetSpec describes a page of an offset pagination. Offset is the position of the first
// result, zero for the first page; PageSize is the number of results a page holds, and a
// zero PageSize selects no results.
type OffsetSpec struct {
	// Offset is the position of the first result of the page.
	Offset int
	// PageSize is the number of results a page holds.
	PageSize int
}

// NewOffsetPagination returns a pagination of pages of spec.PageSize results, starting at
// result spec.Offset. It returns an error if either is negative.
func NewOffsetPagination(spec OffsetSpec) (Pagination, error) {
	if spec.Offset < 0 {
		return nil, errors.Errorf("offset should be greater than zero. Offset: %d", spec.Offset)
	}
	if spec.PageSize < 0 {
		return nil, errors.Errorf("page size should be greater than zero. pageSize: %d", spec.PageSize)
	}
	return &offset{Offset: spec.Offset, PageSize: spec.PageSize}, nil
}

// at returns the page of p's size that starts at o, or the empty pagination when o is
// negative.
func (p *offset) at(o int) Pagination {
	if o < 0 {
		return NewEmptyPagination()
	}
	return &offset{Offset: o, PageSize: p.PageSize}
}

func (p *offset) Serialize() ([]byte, error) {
	ret, err := json.Marshal(p)
	return ret, err
}

// OffsetPaginationFromRaw deserializes a cursor produced by Serialize. It returns an
// error for a malformed cursor, or one whose offset or page size is negative.
func OffsetPaginationFromRaw(raw []byte) (Pagination, error) {
	var k offset
	err := json.Unmarshal(raw, &k)
	if err != nil {
		return nil, err
	}
	return NewOffsetPagination(OffsetSpec(k))
}

func (p *offset) Prev() (Pagination, error) { return p.at(p.Offset - p.PageSize), nil }
func (p *offset) Next() (Pagination, error) { return p.at(p.Offset + p.PageSize), nil }

func (p *offset) Equal(other Pagination) bool {
	otherOffset, ok := other.(*offset)
	if !ok {
		return false
	}

	return p.Offset == otherOffset.Offset &&
		p.PageSize == otherOffset.PageSize
}
