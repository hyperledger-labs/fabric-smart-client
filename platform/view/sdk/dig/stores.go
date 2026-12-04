/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// StoreOpenerEntry provides a vdriver.StoreOpener into the dig value group
// "fsc-store-openers", whose entries `node migrate` calls. An SDK provides one
// during Install; SDKs nested in each other share one container, so every entry
// is reached.
type StoreOpenerEntry struct {
	dig.Out
	Opener vdriver.StoreOpener `group:"fsc-store-openers"`
}

// StoreOpenerFunc adapts a function to a vdriver.StoreOpener.
type StoreOpenerFunc func(ctx context.Context) error

// OpenStores calls f.
func (f StoreOpenerFunc) OpenStores(ctx context.Context) error { return f(ctx) }

// storeOpeners is the vdriver.StoreOpener registered in the node's registry. It
// resolves the group when called, after every SDK has installed, calls every
// entry, and joins their errors.
type storeOpeners struct{ c *dig.Container }

func (s storeOpeners) OpenStores(ctx context.Context) error {
	return s.c.Invoke(func(in struct {
		dig.In
		Openers []vdriver.StoreOpener `group:"fsc-store-openers"`
	},
	) error {
		var errs []error
		for _, o := range in.Openers {
			errs = append(errs, o.OpenStores(ctx))
		}
		return errors.Join(errs...)
	})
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
