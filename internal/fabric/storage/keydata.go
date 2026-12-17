/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// keyDataStore keys a driver's [fstore.KeyDataStore] by [Key]; the Fabric stores share it.
type keyDataStore struct {
	s fstore.KeyDataStore
}

// openKeyDataStore opens with open, one of the store methods of [multiplexed.Driver], the
// persistence configured under configKey.
func openKeyDataStore(
	ctx context.Context,
	cp vstore.Config,
	configKey string,
	open func(context.Context, vstore.PersistenceName, ...string) (fstore.KeyDataStore, error),
	params ...string,
) (keyDataStore, error) {
	name, err := vstore.GetPersistenceName(cp, configKey)
	if err != nil {
		return keyDataStore{}, err
	}
	s, err := open(ctx, name, params...)
	if err != nil {
		return keyDataStore{}, err
	}
	return keyDataStore{s: s}, nil
}

func (s keyDataStore) get(ctx context.Context, key Key) ([]byte, error) {
	return s.s.GetData(ctx, key.UniqueKey())
}

func (s keyDataStore) exists(ctx context.Context, key Key) (bool, error) {
	return s.s.ExistData(ctx, key.UniqueKey())
}

func (s keyDataStore) put(ctx context.Context, key Key, data []byte) error {
	return s.s.PutData(ctx, key.UniqueKey(), data)
}
