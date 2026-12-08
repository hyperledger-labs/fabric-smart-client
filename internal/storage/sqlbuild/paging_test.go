/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlbuild_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
)

func TestZeroPagingWritesNothing(t *testing.T) {
	t.Parallel()

	p := sqlbuild.Paging{}
	require.Nil(t, p.Limit)
	require.Zero(t, p.Offset)

	sql, params := sqlbuild.New().WriteString("SELECT * FROM t").WritePaging(p).Build()
	require.Equal(t, "SELECT * FROM t", sql)
	require.Nil(t, params)
}

func TestWritePaging(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		pag  sqlbuild.Paging
		sql  string
	}{
		{
			name: "limit zero is still written",
			pag:  sqlbuild.Paging{Limit: new(0)},
			sql:  "SELECT * FROM t LIMIT 0",
		},
		{
			name: "limit only",
			pag:  sqlbuild.Paging{Limit: new(5), Offset: 0},
			sql:  "SELECT * FROM t LIMIT 5",
		},
		{
			name: "limit and offset",
			pag:  sqlbuild.Paging{Limit: new(5), Offset: 10},
			sql:  "SELECT * FROM t LIMIT 5 OFFSET 10",
		},
		{
			name: "offset is ignored without a limit",
			pag:  sqlbuild.Paging{Offset: 10},
			sql:  "SELECT * FROM t",
		},
		{
			// No negative row count is meaningful, and none may reach the
			// database as a literal LIMIT.
			name: "a negative limit writes no LIMIT clause",
			pag:  sqlbuild.Paging{Limit: new(-5), Offset: 7},
			sql:  "SELECT * FROM t",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sql, params := sqlbuild.New().WriteString("SELECT * FROM t").WritePaging(tc.pag).Build()
			require.Equal(t, tc.sql, sql)
			// LIMIT and OFFSET are literals, never parameters: squirrel emitted
			// them as literals and the pinned SQL depends on that.
			require.Nil(t, params)
		})
	}
}
