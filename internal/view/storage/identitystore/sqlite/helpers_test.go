/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// tempDataSource returns the data source of a new SQLite file named name.
func tempDataSource(t *testing.T, name string) string {
	t.Helper()
	return "file:" + filepath.Join(t.TempDir(), name+".sqlite") + "?_pragma=busy_timeout(1000)"
}

// openRWDB opens a read pool of maxOpenConns connections (0 means no limit) and
// a one-connection write pool on dataSource in WAL mode, as the SQLite driver
// does, and closes them when the test ends.
func openRWDB(t *testing.T, dataSource string, maxOpenConns int) *sqlstore.RWDB {
	t.Helper()
	sep := "?"
	if strings.Contains(dataSource, "?") {
		sep = "&"
	}
	dataSource += sep + "_pragma=journal_mode(WAL)"
	readDB, err := sql.Open("sqlite", dataSource)
	require.NoError(t, err)
	readDB.SetMaxOpenConns(maxOpenConns)
	writeDB, err := sql.Open("sqlite", dataSource)
	require.NoError(t, err)
	writeDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = readDB.Close(); _ = writeDB.Close() })
	return &sqlstore.RWDB{ReadDB: readDB, WriteDB: writeDB}
}
