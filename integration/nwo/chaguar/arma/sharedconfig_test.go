/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package arma

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func testParties(n int) []Party {
	parties := make([]Party, 0, n)
	for i := 1; i <= n; i++ {
		off := (i - 1) * 100
		parties = append(parties, Party{
			ID: i, Host: "orderer.localhost",
			CACerts:    []string{"/crypto/ca.pem"},
			TLSCACerts: []string{"/crypto/tlsca.pem"},
			SignCert:   fmt.Sprintf("/crypto/orderer%d/cert.pem", i),
			TLSCert:    fmt.Sprintf("/crypto/orderer%d/server.crt", i),
			RouterPort: 6022 + off, AssemblerPort: 6023 + off,
			BatcherPort: 6024 + off, ConsenterPort: 6025 + off,
		})
	}
	return parties
}

// parse renders the parties and reads the result back, so the assertions are made
// against the YAML armageddon will see rather than the structs that produced it.
func parse(t *testing.T, parties []Party) map[string]any {
	t.Helper()

	raw, err := SharedConfigYAML(parties)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &got), "rendered shared config is not valid yaml:\n%s", raw)
	return got
}

func TestSharedConfigYAML(t *testing.T) {
	t.Parallel()

	t.Run("every party carries its four roles on their own ports", func(t *testing.T) {
		t.Parallel()
		got := parse(t, testParties(4))

		parties, ok := got["Parties"].([]any)
		require.True(t, ok)
		require.Len(t, parties, 4)

		for i, raw := range parties {
			p, ok := raw.(map[string]any)
			require.True(t, ok)
			require.Equal(t, i+1, p["PartyID"])

			off := i * 100
			for role, want := range map[string]int{
				"RouterConfig": 6022 + off, "AssemblerConfig": 6023 + off,
				"ConsenterConfig": 6025 + off,
			} {
				entry, ok := p[role].(map[string]any)
				require.True(t, ok, "party %d has no %s", i+1, role)
				require.Equal(t, want, entry["Port"], "%s of party %d", role, i+1)
				require.Equal(t, "orderer.localhost", entry["Host"])
			}
		}
	})

	t.Run("a party runs one batcher, because the image starts one", func(t *testing.T) {
		t.Parallel()
		parties, _ := parse(t, testParties(4))["Parties"].([]any)

		for i, raw := range parties {
			p, _ := raw.(map[string]any)
			batchers, ok := p["BatchersConfig"].([]any)
			require.True(t, ok)
			require.Len(t, batchers, 1, "party %d", i+1)

			b, ok := batchers[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, 1, b["ShardID"])
			require.Equal(t, 6024+i*100, b["Port"])
		}
	})

	t.Run("the roles of a party share its identity", func(t *testing.T) {
		t.Parallel()
		parties, _ := parse(t, testParties(2))["Parties"].([]any)
		p, _ := parties[0].(map[string]any)

		for _, role := range []string{"RouterConfig", "AssemblerConfig", "ConsenterConfig"} {
			entry, _ := p[role].(map[string]any)
			require.Equal(t, "/crypto/orderer1/cert.pem", entry["SignCert"], role)
			require.Equal(t, "/crypto/orderer1/server.crt", entry["ServerTLSCert"], role)
			require.Equal(t, "/crypto/orderer1/server.crt", entry["ClientTLSCert"], role)
		}
	})

	t.Run("MaxPartyID is a key of its own, not one of the batching options", func(t *testing.T) {
		t.Parallel()
		got := parse(t, testParties(4))
		require.Equal(t, 4, got["MaxPartyID"])
	})

	t.Run("the consensus and batching sections carry values", func(t *testing.T) {
		// The orderer applies no defaults when it loads the configuration, and rejects
		// a zero batch timeout or request size when it validates the bootstrap block.
		t.Parallel()
		got := parse(t, testParties(4))

		bft, ok := got["Consensus"].(map[string]any)
		require.True(t, ok)
		smartbft, ok := bft["SmartBFT"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "5s", smartbft["RequestForwardTimeout"])

		batching, ok := got["Batching"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, 1048576, batching["RequestMaxBytes"])

		timeouts, ok := batching["BatchTimeouts"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "500ms", timeouts["BatchCreationTimeout"])

		size, ok := batching["BatchSize"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, 2*1024*1024, size["PreferredMaxBytes"], "a byte count, not the sample's \"2 MB\"")
	})

	t.Run("a network without parties is refused", func(t *testing.T) {
		t.Parallel()
		_, err := SharedConfigYAML(nil)
		require.Error(t, err)
	})

	t.Run("party ids count from one", func(t *testing.T) {
		t.Parallel()
		_, err := SharedConfigYAML([]Party{{ID: 0, Host: "h"}})
		require.ErrorContains(t, err, "count from one")
	})
}
