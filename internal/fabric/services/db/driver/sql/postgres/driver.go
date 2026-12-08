/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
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

func (d *Driver) NewEndorseTx(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	return postgres.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	return postgres.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, name driver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	return postgres.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, name driver.PersistenceName, params ...string) (fdriver.VaultStore, error) {
	return postgres.NewPersistenceWithOpts(ctx, d.cp, d.dbProvider, name, NewVaultStore, params...)
}
