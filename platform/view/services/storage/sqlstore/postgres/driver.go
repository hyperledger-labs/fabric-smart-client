/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"

	idpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/postgres"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

const (
	// Persistence is the persistence type of the Postgres driver.
	Persistence driver.PersistenceType = "postgres"
)

// NewNamedDriver returns a Postgres Driver named [Persistence] that reads its
// persistences from config and opens their databases through dbProvider.
func NewNamedDriver(config driver.Config, dbProvider sqlstore.DBProvider[Opts]) driver.NamedDriver[driver.Driver] {
	return driver.NamedDriver[driver.Driver]{
		Name:   Persistence,
		Driver: newDriverWithDBProvider(config, dbProvider),
	}
}

// NewDriver returns a Postgres Driver that reads its persistences from config.
func NewDriver(config driver.Config) *Driver {
	return newDriverWithDBProvider(config, NewDBProvider())
}

func newDriverWithDBProvider(config driver.Config, dbProvider sqlstore.DBProvider[Opts]) *Driver {
	return &Driver{
		cp:         NewConfigReader(driver.NewPersistences(config)),
		dbProvider: dbProvider,
	}
}

// Driver is a [driver.Driver] that keeps each store in the Postgres database
// of the store's persistence.
type Driver struct {
	cp         *ConfigReader
	dbProvider sqlstore.DBProvider[Opts]
}

// NewKVS implements [driver.Driver].
func (d *Driver) NewKVS(ctx context.Context, spec driver.StoreSpec) (driver.KeyValueStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, ipostgres.NewKeyValueStore, spec.Scope...)
}

// NewBinding implements [driver.Driver].
func (d *Driver) NewBinding(ctx context.Context, spec driver.StoreSpec) (driver.BindingStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idpostgres.NewBindingStore, spec.Scope...)
}

// NewSignerInfo implements [driver.Driver].
func (d *Driver) NewSignerInfo(ctx context.Context, spec driver.StoreSpec) (driver.SignerInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idpostgres.NewSignerInfoStore, spec.Scope...)
}

// NewAuditInfo implements [driver.Driver].
func (d *Driver) NewAuditInfo(ctx context.Context, spec driver.StoreSpec) (driver.AuditInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idpostgres.NewAuditInfoStore, spec.Scope...)
}

// NewPersistence constructs, under ctx, a V backed by the postgres persistence
// configured under name, with its tables named after params: it resolves the
// connection options and the table name, opens the database, and invokes
// constructor to build the store, preparing its schema with
// migrate.CreateSchema. With skipCreateTable it runs no schema step and fails
// with migrate.ErrPending if the store has steps pending.
func NewPersistence[V sqlstore.DBObject](ctx context.Context, cfg *ConfigReader, dbProvider sqlstore.DBProvider[Opts], name driver.PersistenceName, constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name)
	if err != nil {
		return zero, err
	}

	opts := o.Opts(params...)
	table, err := sqlstore.NewTableName(opts.TablePrefix, opts.TableNameParams...)
	if err != nil {
		return zero, err
	}
	dbs, err := dbProvider.Get(ctx, opts)
	if err != nil {
		return zero, errors.Wrap(err, "error opening db")
	}
	// A copy: dbs is shared by every persistence on the data source.
	p, err := constructor(&sqlstore.RWDB{ReadDB: dbs.ReadDB, WriteDB: dbs.WriteDB, QueryTimeout: o.QueryTimeout}, table)
	if err != nil {
		return zero, err
	}
	migrateOpts, err := cfg.MigrateOptions()
	if err != nil {
		return zero, err
	}
	if o.SkipCreateTable {
		migrateOpts = append(migrateOpts, migrate.WithCheckOnly())
	}
	if err := migrate.CreateSchema(ctx, dbs.WriteDB, migrate.Postgres, opts.TablePrefix, p, migrateOpts...); err != nil {
		return zero, err
	}
	return p, nil
}
