/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

const (
	Persistence vdriver.PersistenceType = "postgres"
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

// NewPersistenceWithOpts constructs a V backed by the postgres persistence configured under name and
// params under ctx: it resolves the connection options and the table name, opens the database, and invokes
// constructor to build the store, preparing its schema with migrate.CreateSchema. With skipCreateTable it runs no
// schema step and fails with migrate.ErrPending if the store has steps pending.
func NewPersistenceWithOpts[V drivercommon.DBObject](ctx context.Context, cfg *ConfigProvider, dbProvider DbProvider, name driver.PersistenceName, constructor sqlcommon.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name, params...)
	if err != nil {
		return zero, err
	}

	opts := o.Opts()
	table, err := sqlcommon.NewTableName(opts.TablePrefix, opts.TableNameParams...)
	if err != nil {
		return zero, err
	}
	dbs, err := dbProvider.Get(ctx, opts)
	if err != nil {
		return zero, errors.Wrap(err, "error opening db")
	}
	// A copy: dbs is shared by every persistence on the data source.
	p, err := constructor(&drivercommon.RWDB{ReadDB: dbs.ReadDB, WriteDB: dbs.WriteDB, QueryTimeout: o.QueryTimeout}, table)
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
