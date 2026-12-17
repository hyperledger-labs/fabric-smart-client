/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fns

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

const baseYAML = `
fabric:
  enabled: true
  default:
    default: true
    driver: fabric
    channels:
      - Name: default-channel
`

func newTestService(t *testing.T, raw string) *config.Service {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(raw))
	require.NoError(t, err)
	return cs
}

func TestNewConfig(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
	assert.Equal(t, "default", cfg.DefaultName())

	netConfig, err := cfg.Config("default")
	require.NoError(t, err)
	assert.Equal(t, "fabric", netConfig.Driver)
}

// TestNewConfig_NoDriverReadsFabric checks a network without a driver key reads as the fabric
// driver, whether configured at startup or added with AddNetwork.
func TestNewConfig_NoDriverReadsFabric(t *testing.T) {
	t.Parallel()
	cfg, err := NewConfig(newTestService(t, "fabric:\n  enabled: true\n  default:\n    default: true\n"))
	require.NoError(t, err)
	require.NoError(t, cfg.AddNetwork([]byte("fabric:\n  added:\n    channels:\n      - Name: mychannel\n")))

	for _, name := range []string{"default", "added"} {
		netConfig, err := cfg.Config(name)
		require.NoError(t, err)
		assert.Equal(t, "fabric", netConfig.Driver, name)
	}
}

func TestNewConfig_EmptyIsAllowed(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, `
fabric:
  enabled: true
`)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)
	assert.Empty(t, cfg.Names())
	assert.Empty(t, cfg.DefaultName())
}

func TestAddNetwork_IntoEmptyConfig(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, `
fabric:
  enabled: true
`)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)
	require.Empty(t, cfg.Names())

	err = cfg.AddNetwork([]byte(`
fabric:
  network1:
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"network1"}, cfg.Names())
	// with no explicit default, the only configured network becomes the default
	assert.Equal(t, "network1", cfg.DefaultName())
}

func TestNewConfig_RejectsMultipleExplicitDefaults(t *testing.T) {
	t.Parallel()
	_, err := NewConfig(newTestService(t, `
fabric:
  enabled: true
  network1:
    default: true
    driver: fabric
    channels:
      - Name: mychannel
  network2:
    default: true
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple fabric networks are set as default")
}

func TestNewConfig_RejectsExplicitDefaultAlongsideNamedDefault(t *testing.T) {
	t.Parallel()
	// the network named "default" is implicitly the default, so a second network explicitly
	// marking itself as default is also ambiguous.
	_, err := NewConfig(newTestService(t, `
fabric:
  enabled: true
  default:
    driver: fabric
    channels:
      - Name: default-channel
  network2:
    default: true
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple fabric networks are set as default")
}

func TestAddNetwork_RejectsSecondDefault(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)
	require.Equal(t, "default", cfg.DefaultName())

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    default: true
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple fabric networks are set as default")
	// the live tree must be left untouched
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
	assert.Equal(t, "default", cfg.DefaultName())
}

func TestAddNetwork_Valid(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"default", "network2"}, cfg.Names())
	// the pre-existing default network is preserved
	assert.Equal(t, "default", cfg.DefaultName())

	netConfig, err := cfg.Config("network2")
	require.NoError(t, err)
	assert.Equal(t, "fabric", netConfig.Driver)
}

// TestAddNetwork_RejectsCaseCollidingNetworks checks that network names differing only in case
// are rejected before any validator runs, so a validator never approves one variant while the
// other is merged.
func TestAddNetwork_RejectsCaseCollidingNetworks(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	validator := NetworkConfigValidatorFunc(func(string, ConfigProvider) error {
		t.Error("validator must not run for a payload with colliding keys")
		return nil
	})
	err = cfg.AddNetwork([]byte(`
fabric:
  Network1:
    driver: driver-from-Network1
  network1:
    driver: driver-from-network1
`), validator)
	require.ErrorContains(t, err, "configuration keys [fabric.Network1] and [fabric.network1] collide after lowercasing")
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
	assert.False(t, cs.IsSet("fabric.network1"))
}

// TestAddNetwork_RejectsKeysOutsideNetworks checks that a payload cannot change keys the
// network checks and validators do not see.
func TestAddNetwork_RejectsKeysOutsideNetworks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, payload, wantErr string
	}{
		{
			name:    "other section",
			payload: "fsc:\n  id: evil\nfabric:\n  newnet:\n    driver: fabric\n",
			wantErr: "key [fsc] is not a fabric network section",
		},
		{
			name:    "dotted key into an existing network",
			payload: "fabric:\n  newnet:\n    driver: fabric\nfabric.default.driver: evil\n",
			wantErr: "key [fabric.default.driver] is not a fabric network section",
		},
		{
			name:    "fabric.enabled changed",
			payload: "fabric:\n  enabled: false\n  newnet:\n    driver: fabric\n",
			wantErr: "key [fabric.enabled] cannot change from [true]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := newTestService(t, "fsc:\n  id: alice\n"+baseYAML)
			cfg, err := NewConfig(cs)
			require.NoError(t, err)

			validator := NetworkConfigValidatorFunc(func(string, ConfigProvider) error {
				t.Error("validator must not run for a payload with keys outside its networks")
				return nil
			})
			require.EqualError(t, cfg.AddNetwork([]byte(tc.payload), validator), tc.wantErr)
			assert.ElementsMatch(t, []string{"default"}, cfg.Names())
			assert.Equal(t, "alice", cs.GetString("fsc.id"))
			assert.Equal(t, "fabric", cs.GetString("fabric.default.driver"))
			assert.True(t, cs.GetBool("fabric.enabled"))
		})
	}
}

func TestAddNetwork_AcceptsUnchangedEnabled(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	require.NoError(t, cfg.AddNetwork([]byte("fabric:\n  enabled: true\n  newnet:\n    driver: fabric\n")))
	assert.ElementsMatch(t, []string{"default", "newnet"}, cfg.Names())
}

func TestNewConfig_RejectsNestedNetworks(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, "fabric:\n  net:\n    driver: fabric\n  net.tls:\n    driver: fabric\n")
	_, err := NewConfig(cs)
	require.EqualError(t, err, "fabric network [net.tls] is nested under fabric network [net]")
}

// TestAddNetwork_RejectsNestedNetworks checks that a network whose name extends another one
// with a dotted suffix cannot add keys to it.
func TestAddNetwork_RejectsNestedNetworks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, live, payload, wantErr string
	}{
		{
			name:    "under an existing network",
			live:    baseYAML,
			payload: "fabric:\n  default.tls:\n    driver: fabric\n",
			wantErr: "fabric network [default.tls] is nested under fabric network [default]",
		},
		{
			name:    "within the payload",
			live:    baseYAML,
			payload: "fabric:\n  net:\n    driver: fabric\n  net.tls:\n    driver: fabric\n",
			wantErr: "fabric network [net.tls] is nested under fabric network [net]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := newTestService(t, tc.live)
			cfg, err := NewConfig(cs)
			require.NoError(t, err)

			require.ErrorContains(t, cfg.AddNetwork([]byte(tc.payload)), tc.wantErr)
			assert.ElementsMatch(t, []string{"default"}, cfg.Names())
			assert.False(t, cs.IsSet("fabric.default.tls.driver"))
		})
	}
}

func TestAddNetwork_RejectsExistingNetwork(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  default:
    driver: fabric
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists")

	// the live tree must be left untouched
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
}

func TestAddNetwork_RejectsBadNetworkName(t *testing.T) {
	t.Parallel()
	cases := []string{
		"Bad_Net",  // uppercase and underscore
		"1network", // must start with a letter
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cs := newTestService(t, baseYAML)
			cfg, err := NewConfig(cs)
			require.NoError(t, err)

			err = cfg.AddNetwork([]byte(`
fabric:
  ` + name + `:
    driver: fabric
`))
			require.Error(t, err)
			assert.ElementsMatch(t, []string{"default"}, cfg.Names())
		})
	}
}

func TestAddNetwork_EmptyNetworkName(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  "":
    driver: fabric
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot be empty")
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
}

func TestAddNetwork_RejectsBadChannelName(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: Bad_Channel
`))
	require.Error(t, err)
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
}

func TestAddNetwork_RejectsDuplicateChannelWithinNetwork(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
      - Name: mychannel
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate channel name")
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())
}

func TestAddNetwork_AllowsSameChannelNameAcrossNetworks(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: default-channel
`))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"default", "network2"}, cfg.Names())
}

func TestAddNetwork_RunsCustomValidators(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	cfg, err := NewConfig(cs)
	require.NoError(t, err)

	var seenNetwork string
	reject := NetworkConfigValidatorFunc(func(networkName string, configProvider ConfigProvider) error {
		seenNetwork = networkName
		var netConfig FSNConfig
		require.NoError(t, configProvider.UnmarshalKey("fabric."+networkName, &netConfig))
		if netConfig.Driver != "allowed-driver" {
			return errors.Errorf("driver [%s] is not allowed", netConfig.Driver)
		}
		return nil
	})

	err = cfg.AddNetwork([]byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
`), reject)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "custom validation failed")
	assert.Contains(t, err.Error(), "driver [fabric] is not allowed")
	assert.Equal(t, "network2", seenNetwork)
	// the live tree must be left untouched
	assert.ElementsMatch(t, []string{"default"}, cfg.Names())

	err = cfg.AddNetwork([]byte(`
fabric:
  network3:
    driver: allowed-driver
    channels:
      - Name: mychannel
`), reject)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"default", "network3"}, cfg.Names())
}

func TestFSNProvider_AddNetwork(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	provider, err := NewFSNProvider(cs, nil, nil)
	require.NoError(t, err)

	err = provider.AddNetwork(t.Context(), []byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"default", "network2"}, provider.Names())
}

func TestFSNProvider_AddNetwork_RunsConfiguredValidators(t *testing.T) {
	t.Parallel()
	cs := newTestService(t, baseYAML)
	reject := NetworkConfigValidatorFunc(func(networkName string, _ ConfigProvider) error {
		return errors.Errorf("network [%s] rejected by policy", networkName)
	})
	provider, err := NewFSNProvider(cs, nil, []NetworkConfigValidator{reject})
	require.NoError(t, err)

	err = provider.AddNetwork(t.Context(), []byte(`
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rejected by policy")
	assert.ElementsMatch(t, []string{"default"}, provider.Names())
}

type fakeDriver struct{}

func (*fakeDriver) New(context.Context, string, bool) (driver.FabricNetworkService, error) {
	return nil, nil
}

// A network configured with driver generic, the deprecated alias of fabric, gets the driver
// fabric, and the node warns once.
func TestNewConfig_DriverAlias(t *testing.T) { //nolint:paralleltest // swaps the package logger
	rec := recordLogs(t)
	warnedDriverAlias.Delete("old")
	t.Cleanup(func() { warnedDriverAlias.Delete("old") })
	cs := newTestService(t, `
fabric:
  enabled: true
  old:
    default: true
    driver: generic
  new:
    driver: fabric
`)
	for range 2 {
		cfg, err := NewConfig(cs)
		require.NoError(t, err)
		for _, name := range []string{"old", "new"} {
			c, err := cfg.Config(name)
			require.NoError(t, err)
			assert.Equal(t, "fabric", c.Driver, name)
		}
	}
	provider, err := NewFSNProvider(cs, []NamedDriver{{Name: "fabric", Driver: &fakeDriver{}}}, nil)
	require.NoError(t, err)
	_, err = provider.networks.Get(networkInput{ctx: t.Context(), name: "old"})
	require.NoError(t, err)

	var warnings []string
	for _, m := range rec.Messages() {
		if strings.Contains(m, "deprecated") {
			warnings = append(warnings, m)
		}
	}
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "[old]")
	assert.Contains(t, warnings[0], "[generic]")
	assert.Contains(t, warnings[0], "set driver: fabric")
}

// recordLogs replaces the package logger for the rest of the test and returns what it records.
func recordLogs(t *testing.T) *loggingtest.Recorder {
	t.Helper()
	l, rec := loggingtest.NewTestLogger(t)
	old := logger
	logger = l
	t.Cleanup(func() { logger = old })
	return rec
}
