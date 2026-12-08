/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

const (
	Persistence vdriver.PersistenceType = "sqlite"
)

func NewNamedDriver(config driver.Config, dbProvider DbProvider) driver.NamedDriver {
	return driver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDbProvider(config, dbProvider),
	}
}

func NewDriver(config driver.Config) *Driver {
	return NewDriverWithDbProvider(config, NewDbProvider())
}

func NewDriverWithDbProvider(config driver.Config, dbProvider DbProvider) *Driver {
	return &Driver{
		cp:         NewConfigProvider(drivercommon.NewConfig(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *ConfigProvider
	dbProvider DbProvider
}

func (d *Driver) NewKVS(ctx context.Context, name driver.PersistenceName, params ...string) (driver.KeyValueStore, error) {
	return NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewKeyValueStore, params...)
}

func (d *Driver) NewBinding(ctx context.Context, name driver.PersistenceName, params ...string) (driver.BindingStore, error) {
	return NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewBindingStore, params...)
}

func (d *Driver) NewSignerInfo(ctx context.Context, name driver.PersistenceName, params ...string) (driver.SignerInfoStore, error) {
	return NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewSignerInfoStore, params...)
}

func (d *Driver) NewAuditInfo(ctx context.Context, name driver.PersistenceName, params ...string) (driver.AuditInfoStore, error) {
	return NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewAuditInfoStore, params...)
}

// NewPersistenceWithOpts constructs a V backed by the sqlite persistence configured under name and
// params under ctx: it resolves the connection options and the migrate options of the persistence and calls
// NewPersistence. With skipCreateTable it runs no schema step and fails with migrate.ErrPending if
// the store has steps pending.
func NewPersistenceWithOpts[V drivercommon.DBObject](ctx context.Context, cfg *ConfigProvider, dbProvider DbProvider, name driver.PersistenceName, constructor sqlcommon.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name, params...)
	if err != nil {
		return zero, err
	}
	migrateOpts, err := cfg.MigrateOptions(o.SkipCreateTable)
	if err != nil {
		return zero, err
	}
	opts := Opts{
		DataSource:      o.DataSource,
		SkipPragmas:     o.SkipPragmas,
		MaxOpenConns:    o.MaxOpenConns,
		MaxIdleConns:    *o.MaxIdleConns,
		MaxIdleTime:     *o.MaxIdleTime,
		TablePrefix:     o.TablePrefix,
		TableNameParams: o.TableNameParams,
		Tracing:         o.Tracing,
	}
	return NewPersistence(ctx, dbProvider, opts, o.QueryTimeout, constructor, migrateOpts...)
}

// NewPersistence opens the database of opts through dbProvider under ctx, builds a V over it with
// constructor, naming its tables after opts.TablePrefix and opts.TableNameParams, and prepares its
// schema under ctx with migrate.CreateSchema and migrateOpts. queryTimeout bounds each statement of the
// store; zero adds no deadline.
func NewPersistence[V drivercommon.DBObject](ctx context.Context, dbProvider DbProvider, opts Opts, queryTimeout time.Duration, constructor sqlcommon.PersistenceConstructor[V], migrateOpts ...migrate.Option) (V, error) {
	var zero V

	table, err := sqlcommon.NewTableName(opts.TablePrefix, opts.TableNameParams...)
	if err != nil {
		return zero, err
	}
	dbs, err := dbProvider.Get(ctx, opts)
	if err != nil {
		return zero, errors.Wrap(err, "error opening db")
	}
	// A copy: dbs is shared by every persistence on the data source.
	p, err := constructor(&drivercommon.RWDB{ReadDB: dbs.ReadDB, WriteDB: dbs.WriteDB, QueryTimeout: queryTimeout}, table)
	if err != nil {
		return zero, err
	}
	if err := migrate.CreateSchema(ctx, dbs.WriteDB, migrate.SQLite, opts.TablePrefix, p, migrateOpts...); err != nil {
		return zero, err
	}
	return p, nil
}
