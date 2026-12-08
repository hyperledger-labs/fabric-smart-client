/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package mem

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/sqlite"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/memory"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	viewsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

const Persistence vdriver.PersistenceType = "memory"

type Driver struct {
	dbProvider viewsqlite.DbProvider
}

func NewNamedDriver(dbProvider viewsqlite.DbProvider) fdbdriver.NamedDriver {
	return fdbdriver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDbProvider(dbProvider),
	}
}

func NewDriver() *Driver {
	return NewDriverWithDbProvider(viewsqlite.NewDbProvider())
}

func NewDriverWithDbProvider(dbProvider viewsqlite.DbProvider) *Driver {
	return &Driver{dbProvider: dbProvider}
}

func (d *Driver) NewEndorseTx(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, _ driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, _ driver.PersistenceName, params ...string) (fdriver.VaultStore, error) {
	return newPersistence(ctx, d.dbProvider, sqlite.NewVaultStore, params...)
}

// newPersistence constructs a V backed by an in-memory sqlite database, using params to compute
// its table names.
func newPersistence[V common.DBObject](ctx context.Context, dbProvider viewsqlite.DbProvider, constructor sqlcommon.PersistenceConstructor[V], params ...string) (V, error) {
	return viewsqlite.NewPersistence(ctx, dbProvider, mem.Op.GetOpts(params...), 0, constructor)
}
