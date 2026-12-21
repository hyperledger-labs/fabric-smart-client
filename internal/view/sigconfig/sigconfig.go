/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sigconfig reads the configuration of the signature services a node builds.
package sigconfig

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

// CacheSizeKey bounds the signers, and the verifiers, each signature service of the node keeps
// in its caches.
const CacheSizeKey = "fsc.sig.cache.size"

// Config is the part of a node's configuration CacheSizeFromConfig reads.
type Config interface {
	IsSet(key string) bool
	GetInt(key string) int
}

// CacheSize is the bound of fsc.sig.cache.size, which the view SDK reads once and the SDKs
// that build signature services take from the container.
type CacheSize int

// CacheSizeFromConfig returns fsc.sig.cache.size, or sig.DefaultCacheSize if it is not set. A
// value below 1 is an error: the caches cannot be disabled.
func CacheSizeFromConfig(c Config) (CacheSize, error) {
	if !c.IsSet(CacheSizeKey) {
		return sig.DefaultCacheSize, nil
	}
	size := c.GetInt(CacheSizeKey)
	if size < 1 {
		return 0, errors.Errorf("invalid %s: expect a value >= 1, got %d", CacheSizeKey, size)
	}
	return CacheSize(size), nil
}
