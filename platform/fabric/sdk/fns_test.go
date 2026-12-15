/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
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

// fnsProviderOf runs the newFNSProvider dig constructor over drivers.
func fnsProviderOf(t *testing.T, drivers ...fns.NamedDriver) (*fns.FSNProvider, error) {
	t.Helper()
	return newFNSProvider(struct {
		dig.In
		ConfigService fns.DynamicConfigService
		Drivers       []fns.NamedDriver `group:"fabric-platform-drivers"`
	}{
		ConfigService: fabricEnabledConfig(t),
		Drivers:       drivers,
	})
}

// Two Fabric platform drivers, or two Fabric storage drivers, of one name fail the node at
// startup with an error that names it; distinct names do not.
func TestFabricDriverGroupsRejectDuplicateNames(t *testing.T) {
	t.Parallel()
	_, err := fnsProviderOf(t, fns.NamedDriver{Name: "fabric"}, fns.NamedDriver{Name: "chaguar"})
	require.NoError(t, err)
	_, err = fnsProviderOf(t, fns.NamedDriver{Name: "fabric"}, fns.NamedDriver{Name: "fabric"})
	require.EqualError(t, err, "two Fabric platform drivers are named [fabric] in the fabric-platform-drivers group")

	cfg := fabricEnabledConfig(t)
	db := &fakeDBDriver{}
	_, err = multiplexedDriverOf(cfg, fstore.NamedDriver{Name: "memory", Driver: db}, fstore.NamedDriver{Name: "sqlite", Driver: db})
	require.NoError(t, err)
	_, err = multiplexedDriverOf(cfg, fstore.NamedDriver{Name: "memory", Driver: db}, fstore.NamedDriver{Name: "memory", Driver: db})
	require.EqualError(t, err, "two storage drivers are named [memory] in the fabric-db-drivers group")
}

// The dig.In tags must spell the group constants, which a struct tag cannot reference.
func TestGroupTagsMatchConstants(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		constructor any
		group       string
	}{
		"newFNSProvider":       {newFNSProvider, PlatformDriversGroup},
		"newMultiplexedDriver": {newMultiplexedDriver, DBDriversGroup},
	} {
		in := reflect.TypeOf(tc.constructor).In(0)
		field, ok := in.FieldByName("Drivers")
		require.True(t, ok, name)
		require.Equal(t, tc.group, field.Tag.Get("group"), name)
	}
}
