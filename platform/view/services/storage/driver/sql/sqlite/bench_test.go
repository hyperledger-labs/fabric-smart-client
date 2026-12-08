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

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

func BenchmarkReadExistingSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.ReadExisting(b, db)
}

func BenchmarkReadNonExistingSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.ReadNonExisting(b, db)
}

func BenchmarkWriteOneSqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.WriteOne(b, db)
}

func BenchmarkWriteManySqlite(b *testing.B) {
	db, err := newTestKeyValueStore(b.Context(), b.TempDir())
	require.NoError(b, err)
	defer func() { _ = db.Close() }()

	common.WriteMany(b, db)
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
	table, err := common.NewTableName(o.TablePrefix, o.TableNameParams...)
	if err != nil {
		return nil, err
	}
	p, err := NewKeyValueStore(dbs, table)
	if err != nil {
		return nil, err
	}
	if err := p.CreateSchema(ctx); err != nil {
		return nil, err
	}
	return p, nil
}
