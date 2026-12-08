/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// StoreOpenerEntry provides a vdriver.StoreOpener into the dig value group
// "fsc-store-openers", whose entries `node migrate` calls. A module provides one in
// Install; a hand-written SDK provides one before calling the Install of the SDK it
// wraps. The view module collects the group in Init, so an entry provided later is
// not reached.
type StoreOpenerEntry struct {
	dig.Out
	Opener vdriver.StoreOpener `group:"fsc-store-openers"`
}

// StoreOpenerFunc adapts a function to a vdriver.StoreOpener.
type StoreOpenerFunc func(ctx context.Context) error

// OpenStores calls f.
func (f StoreOpenerFunc) OpenStores(ctx context.Context) error { return f(ctx) }

// storeOpeners is the vdriver.StoreOpener registered in the node's registry. It calls every
// entry of the group and joins their errors.
type storeOpeners []vdriver.StoreOpener

func (s storeOpeners) OpenStores(ctx context.Context) error {
	var errs []error
	for _, o := range s {
		errs = append(errs, o.OpenStores(ctx))
	}
	return errors.Join(errs...)
}

// registerStoreOpeners registers the entries of the group "fsc-store-openers" in the registry
// as one storeOpeners. The view module's Init calls it, once every module has installed.
func registerStoreOpeners(in struct {
	dig.In
	Registry vdriver.Registry
	Openers  []vdriver.StoreOpener `group:"fsc-store-openers"`
},
) error {
	return in.Registry.RegisterService(storeOpeners(in.Openers))
}

// migratingGate reports the node not ready with reason "migrating" while a store
// of this process runs schema steps or waits for the migration lock, such as a
// vault converted when its channel opens after the listeners started.
type migratingGate struct{}

func (migratingGate) NotReady() (string, bool) { return "migrating", migrate.InProgress() }

// ErrMemoryFallback is returned by a store opener when a store uses the memory
// driver because it names no persistence and fsc.persistences.default is not
// defined: `node migrate` would prepare nothing that persists.
var ErrMemoryFallback = errors.New("a store names no persistence and fsc.persistences.default is not defined, so it uses memory; define a persistence")

// newViewStoreOpener opens the view stores: the KVS, binding, signer info and
// audit info stores. dig builds each store once, so resolving them is opening
// them. Each is resolved on its own, so every failing store is reported.
func newViewStoreOpener(c *dig.Container) StoreOpenerEntry {
	return StoreOpenerEntry{Opener: StoreOpenerFunc(func(context.Context) error {
		err := errors.Join(
			c.Invoke(func(*kvs.KVS) {}),
			c.Invoke(func(driver.BindingStore) {}),
			c.Invoke(func(driver.SignerInfoStore) {}),
			c.Invoke(func(driver.AuditInfoStore) {}),
		)
		return errors.Join(err, c.Invoke(func(d multiplexed.Driver) error {
			if d.FellBackToMemory() {
				return ErrMemoryFallback
			}
			return nil
		}))
	})}
}

// The store providers have no context: the SDK builds its stores in Install, which takes none.
func newBindingStore(cp driver.Config, d multiplexed.Driver) (driver.BindingStore, error) {
	return storage.NewBindingStore(context.Background(), cp, d)
}

func newSignerInfoStore(cp driver.Config, d multiplexed.Driver) (driver.SignerInfoStore, error) {
	return storage.NewSignerInfoStore(context.Background(), cp, d)
}

func newAuditInfoStore(cp driver.Config, d multiplexed.Driver) (driver.AuditInfoStore, error) {
	return storage.NewAuditInfoStore(context.Background(), cp, d)
}
