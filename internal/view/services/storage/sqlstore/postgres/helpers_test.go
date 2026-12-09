/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
)

func TestMain(m *testing.M) { os.Exit(postgrestest.RunTests(m)) }

// setupDB returns the data source of a fresh database on the shared test server.
func setupDB(tb testing.TB) string {
	tb.Helper()
	return postgrestest.NewTestDB(tb)
}
