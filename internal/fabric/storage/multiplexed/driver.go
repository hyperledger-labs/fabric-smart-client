/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiplexed

import (
	"context"
	"sync/atomic"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
)

func NewDriver(config vstore.Config, ds ...driver.NamedDriver) Driver {
	drivers := make(map[vstore.PersistenceType]driver.Driver, len(ds))
	for _, d := range ds {
		drivers[d.Name] = d.Driver
	}
	return Driver{
		drivers:  drivers,
		config:   vstore.NewPersistences(config),
		fellBack: &atomic.Bool{},
	}
}

type Driver struct {
	drivers  map[vstore.PersistenceType]driver.Driver
	config   vstore.PersistenceConfig
	fellBack *atomic.Bool
}

// FellBackToMemory reports whether a store created by d uses the memory driver because it
// names no persistence and no default persistence is defined. `node migrate` fails if so.
func (d Driver) FellBackToMemory() bool { return d.fellBack != nil && d.fellBack.Load() }

func (d Driver) NewEndorseTx(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.EndorseTxStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewEndorseTx(ctx, name, params...)
}

func (d Driver) NewMetadata(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.MetadataStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewMetadata(ctx, name, params...)
}

func (d Driver) NewEnvelope(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.EnvelopeStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewEnvelope(ctx, name, params...)
}

func (d Driver) NewVault(ctx context.Context, name vstore.PersistenceName, params ...string) (driver.VaultStore, error) {
	dr, err := d.getDriver(name)
	if err != nil {
		return nil, err
	}
	return dr.NewVault(ctx, name, params...)
}

// CheckDriver returns an error if name has a persistence type with no Fabric store driver
// in d. The Fabric store drivers are in-tree: a third-party storage driver of the view
// platform serves no Fabric store. A persistence with no type, which falls back to memory,
// passes.
func (d Driver) CheckDriver(name vstore.PersistenceName) error {
	t, err := d.config.GetDriverType(name)
	if err != nil {
		return err
	}
	if _, ok := d.drivers[t]; len(t) > 0 && !ok {
		return errors.Errorf("fabric stores need an in-tree driver for persistence type [%s]", t)
	}
	return nil
}

func (d Driver) getDriver(name vstore.PersistenceName) (driver.Driver, error) {
	if err := d.CheckDriver(name); err != nil {
		return nil, err
	}
	return multiplexed.GetDriverTracked(d.config, d.drivers, name, d.fellBack)
}
