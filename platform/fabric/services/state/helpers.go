/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func getVaultProvider(sp view.ServiceProvider) (VaultProvider, error) {
	return lookup.Get[VaultProvider](sp)
}

func GetVault(sp view.ServiceProvider) (Vault, error) {
	vp, err := getVaultProvider(sp)
	if err != nil {
		return nil, err
	}
	fsc, ch, err := fabric.GetDefaultChannel(sp)
	if err != nil {
		return nil, err
	}
	ws, err := vp.Vault(fsc.Name(), ch.Name())
	if err != nil {
		return nil, err
	}
	return ws, nil
}

func GetVaultForChannel(sp view.ServiceProvider, channel string) (Vault, error) {
	vp, err := getVaultProvider(sp)
	if err != nil {
		return nil, err
	}
	fns, err := fabric.GetDefaultFNS(sp)
	if err != nil {
		return nil, err
	}
	ws, err := vp.Vault(fns.Name(), channel)
	if err != nil {
		return nil, err
	}
	return ws, nil
}
