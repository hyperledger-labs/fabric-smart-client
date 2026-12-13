/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/multiplexed"
)

// newKeyValueStore constructs a KeyValueStore backed by the persistence configured under
// "fsc.kvs.persistence", resolved through d and opened under ctx.
func newKeyValueStore(ctx context.Context, cp vstore.Config, d multiplexed.Driver, params ...string) (vstore.KeyValueStore, error) {
	name, err := vstore.GetPersistenceName(cp, "fsc.kvs.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewKVS(ctx, vstore.StoreSpec{Persistence: name, Scope: params})
}

// NewFromConfig returns the node's default KVS: the store fsc.kvs.persistence names, opened
// through d, in the "_default" namespace, with the cache size of fsc.kvs.cache.size
// (DefaultCacheSize if unset; an error if below 1).
func NewFromConfig(c driver.ConfigService, d multiplexed.Driver) (*KVS, error) {
	size, err := cacheSizeFromConfig(c)
	if err != nil {
		return nil, err
	}
	// A dig provider has no context: the SDK builds its stores in Install, which takes none.
	store, err := newKeyValueStore(context.Background(), c, d)
	if err != nil {
		return nil, err
	}
	return New(store, "_default", size)
}
