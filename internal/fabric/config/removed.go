/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// removedNetworkKeys holds keys RELATIVE to one Fabric network, checked by
// checkRemovedNetworkKeys with a "fabric.<network>." prefix. A network's name is only known
// at runtime, so these cannot be stored fully qualified. Removed keys of the node's own
// configuration are in tlsconfig.CheckRemovedConfigKeys.
//
// The ordering.* pair shadowed the network block for orderer connections alone, so the same
// two settings had two homes and the narrower one silently won. The network block now applies
// to every connection, orderers included — which makes a leftover ordering.tlsEnabled: false
// a silent switch from plaintext to TLS, the one entry in this migration whose loss changes
// behaviour rather than just failing to parse. ordering.* is read key by key with GetInt and
// IsSet, never decoded into a struct, so only this table can catch it.
var removedNetworkKeys = map[string]string{
	"ordering.tlsenabled":            "tls.enabled",
	"ordering.tlsclientauthrequired": "tls.clientAuthEnabled",
}

// checkRemovedNetworkKeys returns an error naming every no-longer-supported key of ONE Fabric
// network present in the configuration, together with the key that replaces it.
//
// prefix is that network's key prefix, ending in a dot: "fabric.mynet." or "fabric." for the
// default network. The entries in [removedNetworkKeys] are relative to it, so the prefix is
// PREPENDED to reach the configured key — it is not a filter. Getting that backwards makes
// every entry unreachable, since no relative key starts with "fabric.".
//
// It checks with IsSet, not RawSubtree: every key in the table is a leaf value, and
// RawSubtree reports only subtrees.
func checkRemovedNetworkKeys(src interface{ IsSet(key string) bool }, prefix string) error {
	var errs []error
	for gone, replacement := range removedNetworkKeys {
		if src.IsSet(prefix + gone) {
			errs = append(errs, errors.Errorf("configuration key [%s] has been removed; use [%s] instead",
				prefix+gone, prefix+replacement))
		}
	}
	return errors.Join(errs...)
}
