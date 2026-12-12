/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory

import (
	"context"

	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

const Persistence driver.PersistenceType = "memory"

type Driver struct {
	dbProvider sqlite.DBProvider
}

func NewNamedDriver(dbProvider sqlite.DBProvider) driver.NamedDriver[driver.Driver] {
	return driver.NamedDriver[driver.Driver]{
		Name:   Persistence,
		Driver: &Driver{dbProvider: dbProvider},
	}
}

func NewDriver() *Driver {
	return &Driver{dbProvider: sqlite.NewDBProvider()}
}

func (d *Driver) NewKVS(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.KeyValueStore, error) {
	return newPersistence(ctx, d.dbProvider, isqlite.NewKeyValueStore, params...)
}

func (d *Driver) NewBinding(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.BindingStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewBindingStore, params...)
}

func (d *Driver) NewSignerInfo(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.SignerInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewSignerInfoStore, params...)
}

func (d *Driver) NewAuditInfo(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.AuditInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewAuditInfoStore, params...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V sqlstore.DBObject](ctx context.Context, dbProvider sqlite.DBProvider, constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	return sqlite.NewPersistenceWithOpts(ctx, dbProvider, Opts(params...), 0, constructor)
}
