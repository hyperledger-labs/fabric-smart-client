/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlbuild_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
)

// The same statement in both styles: only the placeholders differ, and the parameters
// are the same values in the same order.
func TestBuilderPlaceholderStyles(t *testing.T) {
	t.Parallel()

	build := func(p sqlbuild.Placeholder) (string, []sqlbuild.Param) {
		return sqlbuild.NewWith(p).
			WriteString("INSERT INTO t (a, b) VALUES ").
			WriteTuples([]sqlbuild.Tuple{{1, "x"}, {2, "y"}}).
			WriteWhere(sqlbuild.Eq("a", 3), sqlbuild.In("b", "p", "q")).
			Build()
	}

	dollar, dollarParams := build(sqlbuild.Dollar)
	require.Equal(t, "INSERT INTO t (a, b) VALUES ($1,$2),($3,$4) WHERE a = $5 AND b IN ($6,$7)", dollar)
	question, questionParams := build(sqlbuild.Question)
	require.Equal(t, "INSERT INTO t (a, b) VALUES (?,?),(?,?) WHERE a = ? AND b IN (?,?)", question)
	require.Equal(t, dollarParams, questionParams)

	newSQL, _ := sqlbuild.New().WriteParam(1).Build()
	require.Equal(t, "$1", newSQL, "New writes Dollar placeholders")
}

// SQLite binds a ? statement by position.
func TestQuestionBindsOnSQLite(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	query, params := sqlbuild.NewWith(sqlbuild.Question).
		WriteString("SELECT ").WriteParam(7).WriteString(" - ").WriteParam(35).
		Build()
	var diff int
	require.NoError(t, db.QueryRowContext(t.Context(), query, params...).Scan(&diff))
	require.Equal(t, -28, diff)
}
