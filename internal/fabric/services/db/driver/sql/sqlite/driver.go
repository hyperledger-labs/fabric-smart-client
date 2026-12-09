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
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

var logger = logging.MustGetLogger()

const (
	Persistence driver.PersistenceType = "sqlite"
)

func NewNamedDriver(config driver.Config, dbProvider sqlite.DBProvider) fdbdriver.NamedDriver {
	return fdbdriver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDBProvider(config, dbProvider),
	}
}

func NewDriverWithDBProvider(config driver.Config, dbProvider sqlite.DBProvider) *Driver {
	return &Driver{
		cp:         sqlite.NewConfigReader(driver.NewPersistences(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *sqlite.ConfigReader
	dbProvider sqlite.DBProvider
}

func (d *Driver) NewEndorseTx(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return sqlite.NewPersistence(ctx, d.cp, d.dbProvider, name, NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return sqlite.NewPersistence(ctx, d.cp, d.dbProvider, name, NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return sqlite.NewPersistence(ctx, d.cp, d.dbProvider, name, NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, name driver.PersistenceName, params ...string) (fdriver.VaultStore, error) {
	return sqlite.NewPersistence(ctx, d.cp, d.dbProvider, name, NewVaultStore, params...)
}
