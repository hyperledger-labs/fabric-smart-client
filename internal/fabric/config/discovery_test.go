/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// discoveryChannel loads a core.yaml whose channel ch has the discovery block discovery, and
// returns that channel's discovery timeout and TTL.
func discoveryChannel(t *testing.T, discovery string) (timeout, ttl time.Duration) {
	t.Helper()
	dir := t.TempDir()
	core := "fabric:\n  enabled: true\n  default:\n    default: true\n    channels:\n      - name: ch\n        default: true\n" + discovery
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(core), 0o600))
	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)
	svc, err := config.NewService(cs, "default", true)
	require.NoError(t, err)
	ch := svc.Channel("ch")
	require.NotNil(t, ch)
	return ch.DiscoveryTimeout(), ch.DiscoveryDefaultTTL()
}

// discovery.timeout bounds a discovery request and discovery.ttl is how long results stay
// cached; each key sets only its own value.
func TestDiscoveryTimeoutAndTTL(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		discovery    string
		timeout, ttl time.Duration
	}{
		"unset":        {"", 20 * time.Second, 5 * time.Minute},
		"timeout only": {"        discovery:\n          timeout: 10s\n", 10 * time.Second, 5 * time.Minute},
		"ttl only":     {"        discovery:\n          ttl: 30s\n", 20 * time.Second, 30 * time.Second},
		"both":         {"        discovery:\n          timeout: 10s\n          ttl: 30s\n", 10 * time.Second, 30 * time.Second},
		"negative ttl": {"        discovery:\n          ttl: -1s\n", 20 * time.Second, 5 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			timeout, ttl := discoveryChannel(t, tc.discovery)
			require.Equal(t, tc.timeout, timeout, "timeout")
			require.Equal(t, tc.ttl, ttl, "ttl")
		})
	}
}
