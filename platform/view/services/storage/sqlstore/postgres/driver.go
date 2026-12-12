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
	Persistence driver.PersistenceType = "postgres"
)

func NewNamedDriver(config driver.Config, dbProvider DBProvider) driver.NamedDriver[driver.Driver] {
	return driver.NamedDriver[driver.Driver]{
		Name:   Persistence,
		Driver: newDriverWithDBProvider(config, dbProvider),
	}
}

func NewDriver(config driver.Config) *Driver {
	return newDriverWithDBProvider(config, NewDBProvider())
}

func newDriverWithDBProvider(config driver.Config, dbProvider DBProvider) *Driver {
	return &Driver{
		cp:         NewConfigReader(driver.NewPersistences(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *ConfigReader
	dbProvider DBProvider
}

func (d *Driver) NewKVS(ctx context.Context, name driver.PersistenceName, params ...string) (driver.KeyValueStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, name, ipostgres.NewKeyValueStore, params...)
}

func (d *Driver) NewBinding(ctx context.Context, name driver.PersistenceName, params ...string) (driver.BindingStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, name, idpostgres.NewBindingStore, params...)
}

func (d *Driver) NewSignerInfo(ctx context.Context, name driver.PersistenceName, params ...string) (driver.SignerInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, name, idpostgres.NewSignerInfoStore, params...)
}

func (d *Driver) NewAuditInfo(ctx context.Context, name driver.PersistenceName, params ...string) (driver.AuditInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, name, idpostgres.NewAuditInfoStore, params...)
}

// NewPersistence constructs a V backed by the postgres persistence configured under name and
// params under ctx: it resolves the connection options and the table name, opens the database, and invokes
// constructor to build the store, preparing its schema with migrate.CreateSchema. With skipCreateTable it runs no
// schema step and fails with migrate.ErrPending if the store has steps pending.
func NewPersistence[V sqlstore.DBObject](ctx context.Context, cfg *ConfigReader, dbProvider DBProvider, name driver.PersistenceName, constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name, params...)
	if err != nil {
		return zero, err
	}

	opts := o.Opts()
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
	migrateOpts, err := cfg.MigrateOptions(o.SkipCreateTable)
	if err != nil {
		return zero, err
	}
	if err := migrate.CreateSchema(ctx, dbs.WriteDB, migrate.Postgres, opts.TablePrefix, p, migrateOpts...); err != nil {
		return zero, err
	}
	return p, nil
}
