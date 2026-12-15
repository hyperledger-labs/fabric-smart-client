/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// StoreOpenerEntry provides a driver.StoreOpener into StoreOpenersGroup, whose entries
// `node migrate` calls. A module provides one in Install. The view module collects the
// group in Init, so an entry provided later is not reached.
type StoreOpenerEntry struct {
	dig.Out
	Opener driver.StoreOpener `group:"fsc-store-openers"`
}

// StoreOpenerFunc adapts a function to a driver.StoreOpener.
type StoreOpenerFunc func(ctx context.Context) error

// OpenStores calls f.
func (f StoreOpenerFunc) OpenStores(ctx context.Context) error { return f(ctx) }

// storeOpeners is the driver.StoreOpener registered in the node's registry. It calls every
// entry of the group and joins their errors.
type storeOpeners []driver.StoreOpener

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
	Registry driver.Registry
	Openers  []driver.StoreOpener `group:"fsc-store-openers"`
},
) error {
	return in.Registry.RegisterService(storeOpeners(in.Openers))
}

// migratingGate reports the node not ready with reason "migrating" while a store
// of this process runs schema steps or waits for the migration lock after the
// listeners started, such as the vault of a channel of a network added at runtime.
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
			c.Invoke(func(vstore.BindingStore) {}),
			c.Invoke(func(vstore.SignerInfoStore) {}),
			c.Invoke(func(vstore.AuditInfoStore) {}),
		)
		return errors.Join(err, c.Invoke(func(d multiplexed.Driver) error {
			if d.FellBackToMemory() {
				return ErrMemoryFallback
			}
			return nil
		}))
	})}
}

// The store providers open their store on the persistence that fsc.<store>.persistence
// names. They have no context: the SDK builds its stores in Install, which takes none.
func newBindingStore(cfg vstore.Config, d multiplexed.Driver) (vstore.BindingStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.binding.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewBinding(context.Background(), vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}

func newSignerInfoStore(cfg vstore.Config, d multiplexed.Driver) (vstore.SignerInfoStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.signerinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewSignerInfo(context.Background(), vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}

func newAuditInfoStore(cfg vstore.Config, d multiplexed.Driver) (vstore.AuditInfoStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.auditinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewAuditInfo(context.Background(), vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}
