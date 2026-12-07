/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
)

// NewKeyValueStore constructs a KeyValueStore backed by the persistence configured under
// "fsc.kvs.persistence", resolved through d.
func NewKeyValueStore(cp driver.Config, d multiplexed.Driver, params ...string) (driver.KeyValueStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.kvs.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewKVS(name, params...)
}

// NewFromConfig returns the node's default KVS: the store fsc.kvs.persistence names, opened
// through d, in the "_default" namespace, with the cache size of fsc.kvs.cache.size (see
// CacheSizeFromConfig).
func NewFromConfig(c vdriver.ConfigService, d multiplexed.Driver) (*KVS, error) {
	size, err := CacheSizeFromConfig(c)
	if err != nil {
		return nil, err
	}
	store, err := NewKeyValueStore(c, d)
	if err != nil {
		return nil, err
	}
	return New(store, "_default", size)
}
