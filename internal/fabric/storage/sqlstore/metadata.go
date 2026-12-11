/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// NewMetadataStore returns a transaction-metadata store over table, reading
// through readDB and writing through writeDB. Its queries use $N placeholders,
// which both SQLite and Postgres accept.
func NewMetadataStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout vsqlstore.QueryTimeout) *MetadataStore {
	return &MetadataStore{p: isqlstore.NewSimpleKeyDataStore(writeDB, readDB, table, errorWrapper, timeout)}
}

// MetadataStore stores transaction metadata by key. The first value written
// under a key wins.
type MetadataStore struct {
	p *isqlstore.SimpleKeyDataStore
}

func (s *MetadataStore) GetMetadata(ctx context.Context, key string) ([]byte, error) {
	return s.p.GetData(ctx, key)
}

func (s *MetadataStore) ExistMetadata(ctx context.Context, key string) (bool, error) {
	return s.p.ExistData(ctx, key)
}

// PutMetadata stores data under key unless key already has a value, in which
// case it keeps the stored value and returns nil. Transient data is stored
// again during multi-step endorsement, so a later write is not an error.
func (s *MetadataStore) PutMetadata(ctx context.Context, key string, data []byte) error {
	return s.p.PutData(ctx, key, data)
}

func (s *MetadataStore) CreateSchema(ctx context.Context) error {
	return s.p.CreateSchema(ctx)
}

// StoreName returns the table name; it identifies the store in the versions table.
func (s *MetadataStore) StoreName() string { return s.p.StoreName() }

// Steps returns the store's schema steps. Step 1 creates the table if it does not exist.
func (s *MetadataStore) Steps() []migrate.Step { return s.p.Steps() }
