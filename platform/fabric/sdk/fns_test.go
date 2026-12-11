/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
)

// TestNewFNSProvider drives the newFNSProvider dig constructor directly. dig.DryRun (used by
// TestWiring) validates the graph without running constructor bodies,
// so a direct call is the only way to cover this one. With a network-less config and empty
// driver group it must return a usable *fns.FSNProvider that reports no networks
// and has an empty driver map.
func TestNewFNSProvider(t *testing.T) {
	t.Parallel()

	provider, err := newFNSProvider(struct {
		dig.In
		ConfigService fns.DynamicConfigService
		Drivers       []fns.NamedDriver `group:"fabric-platform-drivers"`
	}{
		ConfigService: fabricEnabledConfig(t),
	})
	require.NoError(t, err)
	require.NotNil(t, provider)
	require.Empty(t, provider.Names())
}
