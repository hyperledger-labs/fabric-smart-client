/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
)

var logger = logging.MustGetLogger()

const (
	Persistence vstore.PersistenceType = "postgres"
)

func NewNamedDriver(config vstore.Config, dbProvider sqlstore.DBProvider[postgres.Opts]) driver.NamedDriver {
	return driver.NamedDriver{
		Name:   Persistence,
		Driver: NewDriverWithDBProvider(config, dbProvider),
	}
}

func NewDriverWithDBProvider(config vstore.Config, dbProvider sqlstore.DBProvider[postgres.Opts]) *Driver {
	return &Driver{
		cp:         postgres.NewConfigReader(vstore.NewPersistences(config)),
		dbProvider: dbProvider,
	}
}

type Driver struct {
	cp         *postgres.ConfigReader
	dbProvider sqlstore.DBProvider[postgres.Opts]
}

func (d *Driver) NewEndorseTx(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.EndorseTxStore, error) {
	return postgres.NewPersistence(ctx, d.cp, d.dbProvider, name, NewEndorseTxStore, params...)
}

func (d *Driver) NewMetadata(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.MetadataStore, error) {
	return postgres.NewPersistence(ctx, d.cp, d.dbProvider, name, NewMetadataStore, params...)
}

func (d *Driver) NewEnvelope(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.EnvelopeStore, error) {
	return postgres.NewPersistence(ctx, d.cp, d.dbProvider, name, NewEnvelopeStore, params...)
}

func (d *Driver) NewVault(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.VaultStore, error) {
	return postgres.NewPersistence(ctx, d.cp, d.dbProvider, name, NewVaultStore, params...)
}
