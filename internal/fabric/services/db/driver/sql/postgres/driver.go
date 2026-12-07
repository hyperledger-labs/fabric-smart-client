/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	fsqlcommon "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	cdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
)

var logger = logging.MustGetLogger()

const (
	Persistence vdriver.PersistenceType = "postgres"
)

func NewNamedDriver(config driver.Config, dbProvider postgres.DbProvider) fdbdriver.NamedDriver {
	return fdbdriver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDbProvider(config, dbProvider),
	}
}

func NewDriverWithDbProvider(config driver.Config, dbProvider postgres.DbProvider) *Driver {
	return &Driver{
		cp:         postgres.NewConfigProvider(drivercommon.NewConfig(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *postgres.ConfigProvider
	dbProvider postgres.DbProvider
}

func (d *Driver) NewEndorseTx(name driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return NewPersistenceWithOpts(d.cp, d.dbProvider, name, NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(name driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return NewPersistenceWithOpts(d.cp, d.dbProvider, name, NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(name driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return NewPersistenceWithOpts(d.cp, d.dbProvider, name, NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(name driver.PersistenceName, params ...string) (cdriver.VaultStore, error) {
	return NewPersistenceWithOpts(d.cp, d.dbProvider, name, NewVaultStore, params...)
}

// NewPersistenceWithOpts constructs a V backed by the postgres persistence configured under name and
// params: it resolves the connection options and table names, opens the database, and invokes
// constructor to build the store, preparing its schema with migrate.CreateSchema. With skipCreateTable it runs no
// schema step and fails with migrate.ErrPending if the store has steps pending.
func NewPersistenceWithOpts[V drivercommon.DBObject](cfg *postgres.ConfigProvider, dbProvider postgres.DbProvider, name driver.PersistenceName, constructor fsqlcommon.PersistenceConstructor[V], params ...string) (V, error) {
	var zero V

	o, err := cfg.GetOpts(name, params...)
	if err != nil {
		return zero, err
	}

	opts := o.Opts()
	dbs, err := dbProvider.Get(opts)
	if err != nil {
		return zero, errors.Wrap(err, "error opening db")
	}
	tables, err := fsqlcommon.GetTableNames(opts.TablePrefix, opts.TableNameParams...)
	if err != nil {
		return zero, err
	}
	// A copy: dbs is shared by every persistence on the data source.
	p, err := constructor(&drivercommon.RWDB{ReadDB: dbs.ReadDB, WriteDB: dbs.WriteDB, QueryTimeout: o.QueryTimeout}, tables)
	if err != nil {
		return zero, err
	}
	migrateOpts, err := cfg.MigrateOptions(o.SkipCreateTable)
	if err != nil {
		return zero, err
	}
	if err := migrate.CreateSchema(context.Background(), dbs.WriteDB, migrate.Postgres, opts.TablePrefix, p, migrateOpts...); err != nil {
		return zero, err
	}
	return p, nil
}
