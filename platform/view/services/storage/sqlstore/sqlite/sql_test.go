/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

func TestSqlite(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	o := Opts{
		DataSource: fmt.Sprintf("file:%s.sqlite?_pragma=busy_timeout(1000)", path.Join(tempDir, "benchmark")),
	}
	sqlstoretest.TestCases(t, func(_ string) (driver.KeyValueStore, error) {
		dbs, err := open(t.Context(), o)
		require.NoError(t, err)
		table, err := sqlstore.NewTableName(o.TablePrefix, o.TableNameParams...)
		require.NoError(t, err)
		p, err := isqlite.NewKeyValueStore(dbs, table)
		require.NoError(t, err)
		require.NoError(t, p.CreateSchema(t.Context()))
		return p, nil
	}, func(p driver.KeyValueStore) *isqlstore.KeyValueStore {
		return p.(*isqlite.KeyValueStore).KeyValueStore
	})
}

func TestGetSqliteDir(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "/test/dir", getDir("file:/test/dir/db.sqlite"))
	assert.Equal(t, "/test/dir", getDir("file:/test/dir/db.sqlite?_txlock=immediate"))
	assert.Equal(t, "/test/dir", getDir("file:/test/dir/db.sqlite?_txlock=immediate&key=val"))
	assert.Equal(t, "/test", getDir("/test/db.sqlite"))
	assert.Equal(t, "relative/path", getDir("relative/path/filename.db"))
}

// TestFolderDoesNotExistError opens a database whose folder cannot exist: its parent is a
// regular file, so creating the folder fails for any user, root included.
func TestFolderDoesNotExistError(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	o := Opts{
		DataSource: fmt.Sprintf("file:%s?_pragma=busy_timeout(1000)", filepath.Join(file, "sub", "db.sqlite")),
	}
	_, err := open(t.Context(), o)
	require.ErrorContains(t, err, "can't open sqlite database file, check that its folder exists and is writable")
	require.True(t, isCantOpen(err), "the SQLite error stays in the chain: %v", err)
}
