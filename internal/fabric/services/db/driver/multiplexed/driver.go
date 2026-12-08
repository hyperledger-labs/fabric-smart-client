/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiplexed

import (
	"context"
	"sync/atomic"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	vmultiplexed "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
)

func NewDriver(config dbdriver.Config, ds ...fdbdriver.NamedDriver) Driver {
	drivers := make(map[vdriver.PersistenceType]fdbdriver.Driver, len(ds))
	for _, d := range ds {
		drivers[d.Name] = d.Driver
	}
	return Driver{
		drivers:  drivers,
		config:   common.NewConfig(config),
		fellBack: &atomic.Bool{},
	}
}

type Driver struct {
	drivers  map[vdriver.PersistenceType]fdbdriver.Driver
	config   dbdriver.PersistenceConfig
	fellBack *atomic.Bool
}

// FellBackToMemory reports whether a store created by d uses the memory driver because it
// names no persistence and no default persistence is defined. `node migrate` fails if so.
func (d Driver) FellBackToMemory() bool { return d.fellBack != nil && d.fellBack.Load() }

func (d Driver) NewEndorseTx(ctx context.Context, name dbdriver.PersistenceName, params ...string) (fdbdriver.EndorseTxStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewEndorseTx(ctx, name, params...)
}

func (d Driver) NewMetadata(ctx context.Context, name dbdriver.PersistenceName, params ...string) (fdbdriver.MetadataStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewMetadata(ctx, name, params...)
}

func (d Driver) NewEnvelope(ctx context.Context, name dbdriver.PersistenceName, params ...string) (fdbdriver.EnvelopeStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewEnvelope(ctx, name, params...)
}

func (d Driver) NewVault(ctx context.Context, name dbdriver.PersistenceName, params ...string) (driver.VaultStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewVault(ctx, name, params...)
}

func (d Driver) getDriver(name dbdriver.PersistenceName) (fdbdriver.Driver, error) {
	return vmultiplexed.GetDriverTracked(d.config, d.drivers, name, d.fellBack)
}
