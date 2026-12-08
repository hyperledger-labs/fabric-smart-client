/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

func GetVaultService(ctx driver.Provider) (VaultService, error) {
	return lookup.Get[VaultService](ctx)
}

func GetVault(ctx driver.Provider) (Vault, error) {
	vs, err := GetVaultService(ctx)
	if err != nil {
		return nil, err
	}
	fsc, ch, err := fabric.GetDefaultChannel(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := vs.Vault(fsc.Name(), ch.Name())
	if err != nil {
		return nil, err
	}
	return ws, nil
}

func GetVaultForChannel(ctx driver.Provider, channel string) (Vault, error) {
	vs, err := GetVaultService(ctx)
	if err != nil {
		return nil, err
	}
	fns, err := fabric.GetDefaultFNS(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := vs.Vault(fns.Name(), channel)
	if err != nil {
		return nil, err
	}
	return ws, nil
}
