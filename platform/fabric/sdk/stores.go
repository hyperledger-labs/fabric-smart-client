/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// newStoreOpener opens the Fabric stores: the endorse tx, metadata and
// envelope stores, and the vault of every channel configured for a network
// that uses the Fabric driver. Other drivers keep no local vault. It opens every store even if one fails, and joins their errors with
// vsdk.ErrMemoryFallback if one of them uses the memory driver by fallback.
func newStoreOpener(c *dig.Container) vsdk.StoreOpenerEntry {
	return vsdk.StoreOpenerEntry{Opener: vsdk.StoreOpenerFunc(func(ctx context.Context) error {
		errs := []error{
			c.Invoke(func(storage.EndorseTxStore) {}),
			c.Invoke(func(storage.MetadataStore) {}),
			c.Invoke(func(storage.EnvelopeStore) {}),
		}
		errs = append(errs, c.Invoke(func(networks *fns.Config, configs fns.Provider, drivers multiplexed.Driver) error {
			var vaultErrs []error
			for _, network := range networks.Names() {
				cs, err := configs.GetConfig(network)
				if err != nil {
					vaultErrs = append(vaultErrs, errors.WithMessagef(err, "failed reading configuration of network [%s]", network))
					continue
				}
				if cs.DriverName() != fabric.DriverName {
					continue
				}
				for _, channel := range cs.ChannelIDs() {
					if _, err := vault.NewStore(ctx, cs.VaultPersistenceName(), drivers, network, channel); err != nil {
						vaultErrs = append(vaultErrs, errors.WithMessagef(err, "failed opening vault of channel [%s] of network [%s]", channel, network))
					}
				}
			}
			if drivers.FellBackToMemory() {
				vaultErrs = append(vaultErrs, vsdk.ErrMemoryFallback)
			}
			return errors.Join(vaultErrs...)
		}))
		return errors.Join(errs...)
	})}
}

// checkStoreDrivers fails if a Fabric store has a persistence type with no in-tree Fabric
// store driver. It reads the persistence names and opens no store: the store opener opens
// the endorse tx, metadata and envelope stores, and the channels of a network that uses
// the Fabric driver open their vaults after this check, when Init opens the networks, or
// when a network is added at runtime.
func checkStoreDrivers(config vdriver.ConfigService, networks *fns.Config, configs fns.Provider, drivers multiplexed.Driver) error {
	for _, key := range []string{"fsc.endorsetx.persistence", "fsc.metadata.persistence", "fsc.envelope.persistence"} {
		name, err := vstore.GetPersistenceName(config, key)
		if err != nil {
			return err
		}
		if err := drivers.CheckDriver(name); err != nil {
			return errors.WithMessagef(err, "failed checking [%s]", key)
		}
	}
	for _, network := range networks.Names() {
		cs, err := configs.GetConfig(network)
		if err != nil {
			return errors.WithMessagef(err, "failed reading configuration of network [%s]", network)
		}
		if cs.DriverName() != fabric.DriverName {
			continue
		}
		if err := drivers.CheckDriver(cs.VaultPersistenceName()); err != nil {
			return errors.WithMessagef(err, "failed checking the vault persistence of network [%s]", network)
		}
	}
	return nil
}
