/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
)

// build renders a SELECT the way a store does, so the assertions are on the
// statement a caller would actually execute.
func build(t *testing.T, p Pagination) (string, []sqlbuild.Param) {
	t.Helper()
	limit, offset, err := PageWindow(p)
	require.NoError(t, err)
	pag := sqlbuild.Paging{Limit: limit, Offset: offset}
	return sqlbuild.New().
		WriteString("SELECT tx_id FROM status").
		WritePaging(pag).
		Build()
}

func TestPageWindowNil(t *testing.T) {
	t.Parallel()

	sql, params := build(t, nil)
	require.Equal(t, "SELECT tx_id FROM status", sql)
	require.Nil(t, params)
}

func TestPageWindowNone(t *testing.T) {
	t.Parallel()

	sql, params := build(t, NewNoPagination())
	require.Equal(t, "SELECT tx_id FROM status", sql)
	require.Nil(t, params)
}

func TestPageWindowEmpty(t *testing.T) {
	t.Parallel()

	sql, params := build(t, NewEmptyPagination())
	require.Equal(t, "SELECT tx_id FROM status LIMIT 0", sql)
	require.Nil(t, params)
}

func TestPageWindowOffset(t *testing.T) {
	t.Parallel()

	p, err := NewOffsetPagination(OffsetSpec{Offset: 0, PageSize: 5})
	require.NoError(t, err)
	sql, _ := build(t, p)
	require.Equal(t, "SELECT tx_id FROM status LIMIT 5", sql)

	p, err = NewOffsetPagination(OffsetSpec{Offset: 10, PageSize: 5})
	require.NoError(t, err)
	sql, _ = build(t, p)
	require.Equal(t, "SELECT tx_id FROM status LIMIT 5 OFFSET 10", sql)
}

type foreignPagination struct{}

func (foreignPagination) Prev() (Pagination, error)  { return nil, nil }
func (foreignPagination) Next() (Pagination, error)  { return nil, nil }
func (foreignPagination) Equal(Pagination) bool      { return false }
func (foreignPagination) Serialize() ([]byte, error) { return nil, nil }

func TestPageWindowRejectsForeignPagination(t *testing.T) {
	t.Parallel()

	_, _, err := PageWindow(foreignPagination{})
	require.ErrorContains(t, err, "invalid pagination option {}")
}

func TestOffsetFromRawRoundTrip(t *testing.T) {
	t.Parallel()

	p, err := NewOffsetPagination(OffsetSpec{Offset: 10, PageSize: 5})
	require.NoError(t, err)
	raw, err := p.Serialize()
	require.NoError(t, err)

	back, err := OffsetPaginationFromRaw(raw)
	require.NoError(t, err)
	require.True(t, back.Equal(p))

	sql, params := build(t, back)
	require.Equal(t, "SELECT tx_id FROM status LIMIT 5 OFFSET 10", sql)
	require.Nil(t, params)
}

// A negative page size renders no LIMIT clause at all, so an unvalidated cursor
// would turn a page request into a full-table read.
func TestOffsetFromRawRejectsNegativeValues(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		`{"offset":0,"pageSize":-1}`,
		`{"offset":-1,"pageSize":5}`,
	} {
		_, err := OffsetPaginationFromRaw([]byte(raw))
		require.Error(t, err, raw)
	}
}
