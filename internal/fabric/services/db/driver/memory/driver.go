/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mem

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	dbsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

const Persistence driver.PersistenceType = "memory"

type Driver struct {
	dbProvider dbsqlite.DBProvider
}

func NewNamedDriver(dbProvider dbsqlite.DBProvider) fdbdriver.NamedDriver {
	return fdbdriver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDBProvider(dbProvider),
	}
}

func NewDriver() *Driver {
	return NewDriverWithDBProvider(dbsqlite.NewDBProvider())
}

func NewDriverWithDBProvider(dbProvider dbsqlite.DBProvider) *Driver {
	return &Driver{dbProvider: dbProvider}
}

func (d *Driver) NewEndorseTx(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, _ driver.PersistenceName, params ...string) (fdriver.VaultStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewVaultStore, params...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V sqlstore.DBObject](ctx context.Context, dbProvider dbsqlite.DBProvider, constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	return dbsqlite.NewPersistenceWithOpts(ctx, dbProvider, memory.Opts(params...), 0, constructor)
}
