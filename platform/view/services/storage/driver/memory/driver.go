/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mem

import (
	"context"

	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

const Persistence vdriver.PersistenceType = "memory"

type Driver struct {
	dbProvider sqlite.DbProvider
}

func NewNamedDriver(dbProvider sqlite.DbProvider) driver.NamedDriver {
	return driver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDbProvider(dbProvider),
	}
}

func NewDriver() *Driver {
	return NewDriverWithDbProvider(sqlite.NewDbProvider())
}

func NewDriverWithDbProvider(dbProvider sqlite.DbProvider) *Driver {
	return &Driver{dbProvider: dbProvider}
}

func (d *Driver) NewKVS(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.KeyValueStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewKeyValueStore, params...)
}

func (d *Driver) NewBinding(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.BindingStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewBindingStore, params...)
}

func (d *Driver) NewSignerInfo(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.SignerInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewSignerInfoStore, params...)
}

func (d *Driver) NewAuditInfo(ctx context.Context, _ driver.PersistenceName, params ...string) (driver.AuditInfoStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewAuditInfoStore, params...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V common.DBObject](ctx context.Context, dbProvider sqlite.DbProvider, constructor sqlcommon.PersistenceConstructor[V], params ...string) (V, error) {
	return sqlite.NewPersistence(ctx, dbProvider, Op.GetOpts(params...), 0, constructor)
}
