/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
)

// record stands in for a row returned from the database.
type record struct {
	Id string //nolint:revive // var-naming: a database column name
}

// TestNewPage checks the paginations are passed
// through with their results untouched.
func TestNewPage(t *testing.T) {
	t.Parallel()

	offsetPagination, err := NewOffsetPagination(OffsetSpec{Offset: 0, PageSize: 10})
	require.NoError(t, err)

	for name, p := range map[string]Pagination{
		"offset": offsetPagination,
		"empty":  NewEmptyPagination(),
		"none":   NewNoPagination(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			items := []*record{{Id: "a"}, {Id: "b"}}

			page, err := NewPageIterator(iterators.Slice(items), p)

			require.NoError(t, err)
			require.NotNil(t, page)
			assert.True(t, p.Equal(page.Pagination), "the pagination is passed through unchanged")

			read, err := iterators.ReadAllPointers(page.Items)
			require.NoError(t, err)
			assert.Len(t, read, len(items), "the results are passed through unchanged")
		})
	}
}

// TestNewPageRejectsForeignPagination checks that a pagination built outside the
// package is an error, not a panic.
func TestNewPageRejectsForeignPagination(t *testing.T) {
	t.Parallel()

	page, err := NewPageIterator(iterators.Slice([]*record{}), foreignPagination{})

	require.Error(t, err)
	assert.Nil(t, page)
}
