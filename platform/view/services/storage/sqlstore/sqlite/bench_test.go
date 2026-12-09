/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"fmt"
	"path"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

func BenchmarkReadExistingSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.ReadExisting(b, db)
}

func BenchmarkReadNonExistingSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.ReadNonExisting(b, db)
}

func BenchmarkWriteOneSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.WriteOne(b, db)
}

func BenchmarkWriteManySqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	sqlstoretest.WriteMany(b, db)
}

func newTestKeyValueStore(ctx context.Context, dir string) (driver.KeyValueStore, error) {
	o := Opts{
		DataSource:   fmt.Sprintf("file:%s.sqlite?_pragma=busy_timeout(1000)", path.Join(dir, "benchmark")),
		MaxIdleConns: 2,
		MaxIdleTime:  2 * time.Minute,
	}
	dbs, err := open(ctx, o)
	if err != nil {
		return nil, err
	}
	table, err := sqlstore.NewTableName(o.TablePrefix, o.TableNameParams...)
	if err != nil {
		return nil, err
	}
	p, err := isqlite.NewKeyValueStore(dbs, table)
	if err != nil {
		return nil, err
	}
	if err := p.CreateSchema(ctx); err != nil {
		return nil, err
	}
	return p, nil
}
