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
	// Opener is the store opener to add to the group.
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

// newViewStoreOpener reports the view stores: the KVS, binding, signer info and
// audit info stores, which provideViewStores opened in Init. Each is resolved on
// its own, so every failing store is reported.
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

// provideViewStores opens the KVS and the binding, signer info and audit info stores under
// ctx and provides them in c. The view module's Init calls it first, so every service that
// needs one of them, in any module's Init or Start, finds it open. A store that fails to open
// is provided with its error, so every service that needs it, and the store opener, fail with
// that error.
func provideViewStores(ctx context.Context, c *dig.Container) error {
	var (
		kv                        *kvs.KVS
		b                         vstore.BindingStore
		si                        vstore.SignerInfoStore
		ai                        vstore.AuditInfoStore
		kvErr, bErr, siErr, aiErr error
	)
	if err := c.Invoke(func(cs driver.ConfigService, cfg vstore.Config, d multiplexed.Driver) {
		kv, kvErr = kvs.NewFromConfig(ctx, cs, d)
		b, bErr = newBindingStore(ctx, cfg, d)
		si, siErr = newSignerInfoStore(ctx, cfg, d)
		ai, aiErr = newAuditInfoStore(ctx, cfg, d)
	}); err != nil {
		return err
	}
	return errors.Join(
		provideOpened(c, kv, kvErr),
		provideOpened(c, b, bErr),
		provideOpened(c, si, siErr),
		provideOpened(c, ai, aiErr),
	)
}

// provideOpened provides in c a constructor of T that returns v and err, the outcome of
// building v in Init. It is provided outside the Invoke that built v, so that a dry-run
// container, which calls no function, still finds T.
func provideOpened[T any](c *dig.Container, v T, err error) error {
	return c.Provide(func() (T, error) { return v, err })
}

// The store constructors open their store under ctx on the persistence that
// fsc.<store>.persistence names.
func newBindingStore(ctx context.Context, cfg vstore.Config, d multiplexed.Driver) (vstore.BindingStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.binding.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewBinding(ctx, vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}

func newSignerInfoStore(ctx context.Context, cfg vstore.Config, d multiplexed.Driver) (vstore.SignerInfoStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.signerinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewSignerInfo(ctx, vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}

func newAuditInfoStore(ctx context.Context, cfg vstore.Config, d multiplexed.Driver) (vstore.AuditInfoStore, error) {
	name, err := vstore.GetPersistenceName(cfg, "fsc.auditinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewAuditInfo(ctx, vstore.StoreSpec{Persistence: name, Scope: []string{"default"}})
}
