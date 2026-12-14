/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"time"

	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

const (
	// Persistence is the persistence type of the SQLite driver.
	Persistence driver.PersistenceType = "sqlite"
)

// NewNamedDriver returns a SQLite Driver named [Persistence] that reads its
// persistences from config and opens their databases through dbProvider.
func NewNamedDriver(config driver.Config, dbProvider sqlstore.DBProvider[Opts]) driver.NamedDriver[driver.Driver] {
	return driver.NamedDriver[driver.Driver]{
		Name:   Persistence,
		Driver: newDriverWithDBProvider(config, dbProvider),
	}
}

// NewDriver returns a SQLite Driver that reads its persistences from config.
func NewDriver(config driver.Config) *Driver {
	return newDriverWithDBProvider(config, NewDBProvider())
}

func newDriverWithDBProvider(config driver.Config, dbProvider sqlstore.DBProvider[Opts]) *Driver {
	return &Driver{
		cp:         NewConfigReader(driver.NewPersistences(config)),
		dbProvider: dbProvider,
	}
}

// Driver is a [driver.Driver] that keeps each store in the SQLite database
// of the store's persistence.
type Driver struct {
	cp         *ConfigReader
	dbProvider sqlstore.DBProvider[Opts]
}

// NewKVS implements [driver.Driver].
func (d *Driver) NewKVS(ctx context.Context, spec driver.StoreSpec) (driver.KeyValueStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, isqlite.NewKeyValueStore, spec.Scope...)
}

// NewBinding implements [driver.Driver].
func (d *Driver) NewBinding(ctx context.Context, spec driver.StoreSpec) (driver.BindingStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idsqlite.NewBindingStore, spec.Scope...)
}

// NewSignerInfo implements [driver.Driver].
func (d *Driver) NewSignerInfo(ctx context.Context, spec driver.StoreSpec) (driver.SignerInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idsqlite.NewSignerInfoStore, spec.Scope...)
}

// NewAuditInfo implements [driver.Driver].
func (d *Driver) NewAuditInfo(ctx context.Context, spec driver.StoreSpec) (driver.AuditInfoStore, error) {
	return NewPersistence(ctx, d.cp, d.dbProvider, spec.Persistence, idsqlite.NewAuditInfoStore, spec.Scope...)
}

// NewPersistence constructs a V backed by the sqlite persistence configured under name and
// params under ctx: it resolves the connection options and the migrate options of the persistence and calls
// NewPersistenceWithOpts. With skipCreateTable it runs no schema step and fails with migrate.ErrPending if
// the store has steps pending.
func NewPersistence[V sqlstore.DBObject](ctx context.Context, cfg *ConfigReader, dbProvider sqlstore.DBProvider[Opts], name driver.PersistenceName, constructor sqlstore.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name, params...)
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
	opts := Opts{
		DataSource:      o.DataSource,
		SkipPragmas:     o.SkipPragmas,
		MaxOpenConns:    o.MaxOpenConns,
		MaxIdleConns:    *o.MaxIdleConns,
		MaxIdleTime:     *o.MaxIdleTime,
		TablePrefix:     o.TablePrefix,
		TableNameParams: o.TableNameParams,
	}
	return NewPersistenceWithOpts(ctx, dbProvider, opts, o.QueryTimeout, constructor, migrateOpts...)
}

// NewPersistenceWithOpts opens the database of opts through dbProvider under ctx, builds a V over it with
// constructor, naming its tables after opts.TablePrefix and opts.TableNameParams, and prepares its
// schema under ctx with migrate.CreateSchema and migrateOpts. queryTimeout bounds each statement of the
// store; zero adds no deadline.
func NewPersistenceWithOpts[V sqlstore.DBObject](ctx context.Context, dbProvider sqlstore.DBProvider[Opts], opts Opts, queryTimeout time.Duration, constructor sqlstore.PersistenceConstructor[V], migrateOpts ...migrate.Option) (V, error) {
	var zero V

	table, err := sqlstore.NewTableName(opts.TablePrefix, opts.TableNameParams...)
	if err != nil {
		return zero, err
	}
	dbs, err := dbProvider.Get(ctx, opts)
	if err != nil {
		return zero, errors.Wrap(err, "error opening db")
	}
	// A copy: dbs is shared by every persistence on the data source.
	p, err := constructor(&sqlstore.RWDB{ReadDB: dbs.ReadDB, WriteDB: dbs.WriteDB, QueryTimeout: queryTimeout}, table)
	if err != nil {
		return zero, err
	}
	if err := migrate.CreateSchema(ctx, dbs.WriteDB, migrate.SQLite, opts.TablePrefix, p, migrateOpts...); err != nil {
		return zero, err
	}
	return p, nil
}
