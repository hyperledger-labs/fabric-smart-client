/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type fakeDriver struct{}

func (*fakeDriver) New(string, bool) (driver.FabricNetworkService, error) {
	return nil, nil
}

// TestNewFNSProvider drives the newFNSProvider dig constructor directly. dig.DryRun (used by
// TestWiring) validates the graph without running constructor bodies,
// so a direct call is the only way to cover this one. With a network-less config and empty
// driver/validator groups it must return a usable *core.FSNProvider that reports no networks
// and has an empty driver map.
func TestNewFNSProvider(t *testing.T) {
	t.Parallel()

	provider, err := newFNSProvider(struct {
		dig.In
		ConfigService core.DynamicConfigService
		Drivers       []core.NamedDriver            `group:"fabric-platform-drivers"`
		Validators    []core.NetworkConfigValidator `group:"fabric-network-config-validators"`
	}{
		ConfigService: fabricEnabledConfig(t),
	})
	require.NoError(t, err)
	require.NotNil(t, provider)
	require.Empty(t, provider.Names())
	require.Empty(t, provider.Drivers())
}

// TestNewFNSProviderFoldsDrivers covers the branch that folds the injected driver group into the
// provider's internal driver map and asserts the resulting map state.
func TestNewFNSProviderFoldsDrivers(t *testing.T) {
	t.Parallel()

	fakeD := &fakeDriver{}
	provider, err := newFNSProvider(struct {
		dig.In
		ConfigService core.DynamicConfigService
		Drivers       []core.NamedDriver            `group:"fabric-platform-drivers"`
		Validators    []core.NetworkConfigValidator `group:"fabric-network-config-validators"`
	}{
		ConfigService: fabricEnabledConfig(t),
		Drivers:       []core.NamedDriver{{Name: "generic", Driver: fakeD}},
	})
	require.NoError(t, err)
	require.NotNil(t, provider)
	namedDriver := core.NamedDriver{Name: "generic", Driver: fakeD}
	require.Equal(t, map[string]driver.Driver{"generic": namedDriver}, provider.Drivers())
}
