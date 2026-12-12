/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiplexed

import (
	"context"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

var logger = logging.MustGetLogger()

// NewDriver returns a Driver that opens each store with the driver in ds
// named after the type of the store's persistence in config.
func NewDriver(config driver.Config, ds ...driver.NamedDriver[driver.Driver]) Driver {
	drivers := make(map[driver.PersistenceType]driver.Driver, len(ds))
	for _, d := range ds {
		drivers[d.Name] = d.Driver
	}
	return Driver{
		drivers:  drivers,
		config:   driver.NewPersistences(config),
		fellBack: &atomic.Bool{},
	}
}

// Driver is a [driver.Driver] that opens each store with the driver
// registered for the type of the store's persistence; see [GetDriverTracked].
type Driver struct {
	drivers  map[driver.PersistenceType]driver.Driver
	config   driver.PersistenceConfig
	fellBack *atomic.Bool
}

// FellBackToMemory reports whether a store created by d uses the memory driver because it
// names no persistence and no default persistence is defined. `node migrate` fails if so.
func (d Driver) FellBackToMemory() bool { return d.fellBack != nil && d.fellBack.Load() }

// NewKVS implements [driver.Driver].
func (d Driver) NewKVS(ctx context.Context, spec driver.StoreSpec) (driver.KeyValueStore, error) {
	dr, err := d.getDriver(spec.Persistence)
	if err != nil {
		return nil, err
	}
	return dr.NewKVS(ctx, spec)
}

// NewBinding implements [driver.Driver].
func (d Driver) NewBinding(ctx context.Context, spec driver.StoreSpec) (driver.BindingStore, error) {
	dr, err := d.getDriver(spec.Persistence)
	if err != nil {
		return nil, err
	}
	return dr.NewBinding(ctx, spec)
}

// NewSignerInfo implements [driver.Driver].
func (d Driver) NewSignerInfo(ctx context.Context, spec driver.StoreSpec) (driver.SignerInfoStore, error) {
	dr, err := d.getDriver(spec.Persistence)
	if err != nil {
		return nil, err
	}
	return dr.NewSignerInfo(ctx, spec)
}

// NewAuditInfo implements [driver.Driver].
func (d Driver) NewAuditInfo(ctx context.Context, spec driver.StoreSpec) (driver.AuditInfoStore, error) {
	dr, err := d.getDriver(spec.Persistence)
	if err != nil {
		return nil, err
	}
	return dr.NewAuditInfo(ctx, spec)
}

func (d Driver) getDriver(name driver.PersistenceName) (driver.Driver, error) {
	return GetDriverTracked(d.config, d.drivers, name, d.fellBack)
}

// GetDriverTracked returns the driver in drivers registered for the type of the named
// persistence. A store that names no persistence while no default persistence is defined
// falls back to the memory driver, so its state does not survive a restart; GetDriverTracked
// then sets fellBack, if not nil. A multiplexed driver passes its own flag, which its
// FellBackToMemory reads.
func GetDriverTracked[D any](config driver.PersistenceConfig, drivers map[driver.PersistenceType]D, name driver.PersistenceName, fellBack *atomic.Bool) (D, error) {
	var zero D
	t, err := config.GetDriverType(name)
	if err != nil {
		return zero, err
	}
	if len(t) == 0 {
		logger.Warnf("no persistence configured and no fsc.persistences.default defined, using %s persistence: data is lost on restart", memory.Persistence)
		if fellBack != nil {
			fellBack.Store(true)
		}
		t = memory.Persistence
	}
	if dr, ok := drivers[t]; ok {
		return dr, nil
	}
	return zero, errors.Errorf("driver %s not found [%s], registered drivers %v", t, name, slices.Sorted(maps.Keys(drivers)))
}
