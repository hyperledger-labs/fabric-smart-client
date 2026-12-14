/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

func NewKeyValueStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*KeyValueStore, error) {
	name, err := table("kvs")
	if err != nil {
		return nil, err
	}
	return buildKeyValueStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

// KeyValueStore is the Postgres key-value store. Its schema reorders a primary
// key of (pkey, ns) to (ns, pkey) after the table exists.
type KeyValueStore struct {
	*isqlstore.KeyValueStore

	writeDB *sql.DB
	table   string
}

func (db *KeyValueStore) CreateSchema(ctx context.Context) error {
	if err := db.KeyValueStore.CreateSchema(ctx); err != nil {
		return err
	}
	return ReorderPrimaryKey(ctx, db.writeDB, db.table)
}

// Steps returns the store's schema steps. Step 1 creates the table if it does
// not exist and reorders a primary key of (pkey, ns) to (ns, pkey).
func (db *KeyValueStore) Steps() []migrate.Step {
	steps := db.KeyValueStore.Steps()
	steps[0].Go = func(ctx context.Context, q migrate.Execer) error {
		return ReorderPrimaryKeyTx(ctx, q, db.table)
	}
	return steps
}

func buildKeyValueStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *KeyValueStore {
	errorWrapper := &ErrorMapper{}

	return &KeyValueStore{
		KeyValueStore: isqlstore.NewKeyValueStore(writeDB, readDB, table, errorWrapper, timeout, sqlbuild.Dollar),
		writeDB:       writeDB,
		table:         table,
	}
}
