/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewWriteOnceStore returns a write-once key-data store over table, the envelope store's kind,
// reading through readDB and writing through writeDB. Its queries use $N placeholders, which
// both SQLite and Postgres accept.
func NewWriteOnceStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout vsqlstore.QueryTimeout) *KeyDataStore {
	return &KeyDataStore{SimpleKeyDataStore: isqlstore.NewSimpleKeyDataStore(writeDB, readDB, table, errorWrapper, timeout), writeOnce: true}
}

// NewFirstWinsStore returns a key-data store over table that keeps the first value written under
// a key, the metadata store's kind. It reads and writes as [NewWriteOnceStore] does.
func NewFirstWinsStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout vsqlstore.QueryTimeout) *KeyDataStore {
	return &KeyDataStore{SimpleKeyDataStore: isqlstore.NewSimpleKeyDataStore(writeDB, readDB, table, errorWrapper, timeout)}
}

// KeyDataStore stores data by key in one table. Its table name, store name and schema steps are
// those of [isqlstore.SimpleKeyDataStore]. PutData applies the store's write rule; the embedded
// store's PutDataStrict and PutData bypass it and are for this type only.
type KeyDataStore struct {
	*isqlstore.SimpleKeyDataStore
	writeOnce bool
}

// PutData stores data under key. If key already has a value, a write-once store returns nil
// for the same bytes and an error wrapping [driver.ErrConflict] for different ones; a
// first-wins store returns nil. Either way the stored value stays.
func (s *KeyDataStore) PutData(ctx context.Context, key string, data []byte) error {
	if s.writeOnce {
		return s.PutDataStrict(ctx, key, data)
	}
	return s.SimpleKeyDataStore.PutData(ctx, key, data)
}
