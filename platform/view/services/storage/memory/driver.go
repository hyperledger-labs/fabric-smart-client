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

// Persistence is the persistence type of the memory driver.
const Persistence driver.PersistenceType = "memory"

// Driver is a [driver.Driver] that keeps every store in the one in-memory SQLite
// database of the process, apart by table name, so the data is lost on restart.
type Driver struct {
	dbProvider sqlstore.DBProvider[sqlite.Opts]
}

// NewNamedDriver returns a memory Driver named [Persistence] that opens its
// databases through dbProvider.
func NewNamedDriver(dbProvider sqlstore.DBProvider[sqlite.Opts]) driver.NamedDriver[driver.Driver] {
	return driver.NamedDriver[driver.Driver]{
		Name:   Persistence,
		Driver: &Driver{dbProvider: dbProvider},
	}
}

// NewDriver returns a memory Driver with its own database provider, which still
// opens the database every memory Driver of the process shares.
func NewDriver() *Driver {
	return &Driver{dbProvider: sqlite.NewDBProvider()}
}

// NewKVS implements [driver.Driver].
func (d *Driver) NewKVS(ctx context.Context, spec driver.StoreSpec) (driver.KeyValueStore, error) {
	return newPersistence(ctx, d.dbProvider, isqlite.NewKeyValueStore, spec.Scope...)
}

// NewBinding implements [driver.Driver].
func (d *Driver) NewBinding(ctx context.Context, spec driver.StoreSpec) (driver.BindingStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewBindingStore, spec.Scope...)
}

// NewSignerInfo implements [driver.Driver].
func (d *Driver) NewSignerInfo(ctx context.Context, spec driver.StoreSpec) (driver.SignerInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewSignerInfoStore, spec.Scope...)
}

// NewAuditInfo implements [driver.Driver].
func (d *Driver) NewAuditInfo(ctx context.Context, spec driver.StoreSpec) (driver.AuditInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, idsqlite.NewAuditInfoStore, spec.Scope...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V sqlstore.DBObject](ctx context.Context, dbProvider sqlstore.DBProvider[sqlite.Opts], constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	return sqlite.NewPersistenceWithOpts(ctx, dbProvider, Opts(params...), 0, constructor)
}
