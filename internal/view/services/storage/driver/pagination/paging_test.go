/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pagination

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// build renders a SELECT the way a store does, so the assertions are on the
// statement a caller would actually execute.
func build(t *testing.T, p driver.Pagination) (string, []sqlbuild.Param) {
	t.Helper()
	pag := Paging(p)
	return sqlbuild.New().
		WriteString("SELECT tx_id FROM status").
		WritePaging(pag).
		Build()
}

func TestPagingNil(t *testing.T) {
	t.Parallel()

	sql, params := build(t, nil)
	require.Equal(t, "SELECT tx_id FROM status", sql)
	require.Nil(t, params)
}

func TestPagingNone(t *testing.T) {
	t.Parallel()

	sql, params := build(t, None())
	require.Equal(t, "SELECT tx_id FROM status", sql)
	require.Nil(t, params)
}

func TestPagingEmpty(t *testing.T) {
	t.Parallel()

	sql, params := build(t, Empty())
	require.Equal(t, "SELECT tx_id FROM status LIMIT 0", sql)
	require.Nil(t, params)
}

func TestPagingOffset(t *testing.T) {
	t.Parallel()

	p, err := Offset(0, 5)
	require.NoError(t, err)
	sql, _ := build(t, p)
	require.Equal(t, "SELECT tx_id FROM status LIMIT 5", sql)

	p, err = Offset(10, 5)
	require.NoError(t, err)
	sql, _ = build(t, p)
	require.Equal(t, "SELECT tx_id FROM status LIMIT 5 OFFSET 10", sql)
}

type foreignPagination struct{}

func (foreignPagination) Prev() (driver.Pagination, error) { return nil, nil }
func (foreignPagination) Next() (driver.Pagination, error) { return nil, nil }
func (foreignPagination) Equal(driver.Pagination) bool     { return false }
func (foreignPagination) Serialize() ([]byte, error)       { return nil, nil }

func TestPagingPanicsOnForeignPagination(t *testing.T) {
	t.Parallel()

	require.PanicsWithValue(t,
		"invalid pagination option {}",
		func() { Paging(foreignPagination{}) },
	)
}

func TestOffsetFromRawRoundTrip(t *testing.T) {
	t.Parallel()

	p, err := Offset(10, 5)
	require.NoError(t, err)
	raw, err := p.Serialize()
	require.NoError(t, err)

	back, err := OffsetFromRaw(raw)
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
		_, err := OffsetFromRaw([]byte(raw))
		require.Error(t, err, raw)
	}
}
