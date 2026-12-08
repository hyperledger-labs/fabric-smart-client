/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

type KeyValueStore struct {
	*sqlcommon.KeyValueStore

	readDB  *sql.DB
	writeDB sqlcommon.WriteDB
	table   string
}

// kvsColumns declares the key-value table's columns without the primary key,
// for the staging table of a primary-key reorder.
const kvsColumns = "ns TEXT NOT NULL, pkey BYTEA NOT NULL, val BYTEA NOT NULL DEFAULT ''"

// CreateSchema creates the key-value table and reorders a primary key of
// (pkey, ns) to (ns, pkey).
func (db *KeyValueStore) CreateSchema(ctx context.Context) error {
	if err := db.KeyValueStore.CreateSchema(ctx); err != nil {
		return err
	}
	return ReorderPrimaryKey(ctx, db.readDB, db.writeDB, db.table, kvsColumns, "ns, pkey, val")
}

// Steps returns the store's schema steps. Step 1 creates the table if it does
// not exist and reorders a primary key of (pkey, ns) to (ns, pkey).
func (db *KeyValueStore) Steps() []migrate.Step {
	steps := db.KeyValueStore.Steps()
	steps[0].Go = func(ctx context.Context, q migrate.Execer) error {
		return ReorderPrimaryKeyTx(ctx, q, db.table, kvsColumns, "ns, pkey, val")
	}
	return steps
}

func NewKeyValueStore(dbs *drivercommon.RWDB, table sqlcommon.TableName) (*KeyValueStore, error) {
	name, err := table("kvs")
	if err != nil {
		return nil, err
	}
	return buildKeyValueStore(dbs.ReadDB, NewRetryWriteDB(dbs.WriteDB), name, sqlcommon.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildKeyValueStore(readDB *sql.DB, writeDB sqlcommon.WriteDB, table string, timeout sqlcommon.QueryTimeout) *KeyValueStore {
	var wrapper driver.SQLErrorWrapper = &ErrorMapper{}
	return &KeyValueStore{
		KeyValueStore: sqlcommon.NewKeyValueStore(writeDB, readDB, table, wrapper, timeout, sqlcommon.QuestionPlaceholder),
		readDB:        readDB,
		writeDB:       writeDB,
		table:         table,
	}
}
