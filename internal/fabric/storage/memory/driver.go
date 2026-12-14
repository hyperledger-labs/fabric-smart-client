/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vmemory "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

const Persistence vstore.PersistenceType = "memory"

type Driver struct {
	dbProvider sqlstore.DBProvider[vsqlite.Opts]
}

func NewNamedDriver(dbProvider sqlstore.DBProvider[vsqlite.Opts]) driver.NamedDriver {
	return driver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDBProvider(dbProvider),
	}
}

func NewDriver() *Driver {
	return NewDriverWithDBProvider(vsqlite.NewDBProvider())
}

func NewDriverWithDBProvider(dbProvider sqlstore.DBProvider[vsqlite.Opts]) *Driver {
	return &Driver{dbProvider: dbProvider}
}

func (d *Driver) NewEndorseTx(ctx context.Context, _ vstore.PersistenceName, params ...string) (driver.EndorseTxStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, _ vstore.PersistenceName, params ...string) (driver.MetadataStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, _ vstore.PersistenceName, params ...string) (driver.EnvelopeStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, _ vstore.PersistenceName, params ...string) (driver.VaultStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewVaultStore, params...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V sqlstore.DBObject](ctx context.Context, dbProvider sqlstore.DBProvider[vsqlite.Opts], constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	return vsqlite.NewPersistenceWithOpts(ctx, dbProvider, vmemory.Opts(params...), 0, constructor)
}
