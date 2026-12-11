/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
)

// setKeys is a configuration in which exactly the listed keys are set.
type setKeys map[string]bool

func (s setKeys) IsSet(key string) bool { return s[key] }

// Network entries are RELATIVE to their network, so the prefix is prepended to reach the
// configured key; filtering by it instead would skip every entry, since no relative key starts
// with "fabric.".
//
// The value being false is the point: ordering.tlsEnabled: false used to disable TLS for
// orderer connections alone. Now that the network block covers them, a leftover setting
// silently flips plaintext to TLS unless it is rejected here, so presence has to be detected
// regardless of the value.
func TestCheckRemovedNetworkKeys(t *testing.T) {
	t.Parallel()
	// Both prefix shapes NewService produces: a named network, and the default one.
	for _, prefix := range []string{"fabric.mynetwork.", "fabric."} {
		err := config.CheckRemovedNetworkKeys(setKeys{prefix + "ordering.tlsenabled": true}, prefix)
		require.ErrorContains(t, err, "has been removed")
		require.ErrorContains(t, err, prefix+"ordering.tlsenabled",
			"the error must name the key as the operator wrote it")
		require.ErrorContains(t, err, prefix+"tls.enabled",
			"and the replacement, qualified to the same network")
	}

	require.NoError(t, config.CheckRemovedNetworkKeys(setKeys{"fabric.mynetwork.ordering.numretries": true}, "fabric.mynetwork."),
		"a network using only supported keys must pass")
}

// The network check must not reach the node's keys: unifying it with the node check would make
// fsc.tls.clientAuthRequired, a supported key that every NWO node sets, look like the removed
// fabric.<net>.tls.clientAuthRequired.
func TestCheckRemovedNetworkKeysIgnoresNodeKeys(t *testing.T) {
	t.Parallel()
	node := setKeys{"fsc.metrics.prometheus.tls": true, "fsc.tls.clientauthrequired": true}
	require.NoError(t, config.CheckRemovedNetworkKeys(node, "fsc."),
		"the network check must not reject a supported fsc.tls field")
}
