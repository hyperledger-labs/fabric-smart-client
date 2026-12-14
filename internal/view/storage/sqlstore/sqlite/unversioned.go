/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

type KeyValueStore struct {
	*isqlstore.KeyValueStore

	readDB  *sql.DB
	writeDB sqlstore.WriteDB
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

func NewKeyValueStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*KeyValueStore, error) {
	name, err := table("kvs")
	if err != nil {
		return nil, err
	}
	return buildKeyValueStore(dbs.ReadDB, NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildKeyValueStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *KeyValueStore {
	var wrapper driver.SQLErrorWrapper = &ErrorMapper{}
	return &KeyValueStore{
		KeyValueStore: isqlstore.NewKeyValueStore(writeDB, readDB, table, wrapper, timeout, sqlbuild.Question),
		readDB:        readDB,
		writeDB:       writeDB,
		table:         table,
	}
}
