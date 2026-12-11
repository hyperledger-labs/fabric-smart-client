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

// NewEnvelopeStore returns an envelope store over table, reading through readDB
// and writing through writeDB. Its queries use $N placeholders, which both
// SQLite and Postgres accept.
func NewEnvelopeStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout vsqlstore.QueryTimeout) *EnvelopeStore {
	return &EnvelopeStore{p: isqlstore.NewSimpleKeyDataStore(writeDB, readDB, table, errorWrapper, timeout)}
}

// EnvelopeStore is a write-once store of transaction envelopes by key.
type EnvelopeStore struct {
	p *isqlstore.SimpleKeyDataStore
}

func (s *EnvelopeStore) GetEnvelope(ctx context.Context, key string) ([]byte, error) {
	return s.p.GetData(ctx, key)
}

func (s *EnvelopeStore) ExistsEnvelope(ctx context.Context, key string) (bool, error) {
	return s.p.ExistData(ctx, key)
}

// PutEnvelope stores data under key. Writing the value already stored under
// key returns nil; writing a different one returns an error wrapping
// [driver.ErrConflict] and keeps the stored value.
func (s *EnvelopeStore) PutEnvelope(ctx context.Context, key string, data []byte) error {
	return s.p.PutDataStrict(ctx, key, data)
}

func (s *EnvelopeStore) CreateSchema(ctx context.Context) error {
	return s.p.CreateSchema(ctx)
}

// StoreName returns the table name; it identifies the store in the versions table.
func (s *EnvelopeStore) StoreName() string { return s.p.StoreName() }

// Steps returns the store's schema steps. Step 1 creates the table if it does not exist.
func (s *EnvelopeStore) Steps() []migrate.Step { return s.p.Steps() }
