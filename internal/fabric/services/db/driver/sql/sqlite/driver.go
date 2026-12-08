/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

var logger = logging.MustGetLogger()

const (
	Persistence vdriver.PersistenceType = "sqlite"
)

func NewNamedDriver(config driver.Config, dbProvider sqlite.DbProvider) fdbdriver.NamedDriver {
	return fdbdriver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDbProvider(config, dbProvider),
	}
}

func NewDriverWithDbProvider(config driver.Config, dbProvider sqlite.DbProvider) *Driver {
	return &Driver{
		cp:         sqlite.NewConfigProvider(drivercommon.NewConfig(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *sqlite.ConfigProvider
	dbProvider sqlite.DbProvider
}

func (d *Driver) NewEndorseTx(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return sqlite.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return sqlite.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return sqlite.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, name driver.PersistenceName, params ...string) (fdriver.VaultStore, error) {
	return sqlite.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewVaultStore, params...)
}
