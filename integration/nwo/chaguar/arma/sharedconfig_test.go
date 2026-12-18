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

// testPorts are the ports of party 1's roles; party i adds (i-1)*100.
var testPorts = map[Role]int{RoleRouter: 6022, RoleAssembler: 6023, RoleBatcher: 6024, RoleConsenter: 6025}

func testParty(i int) Party {
	nodes := map[Role]Node{}
	for r, port := range testPorts {
		nodes[r] = Node{
			Port:     port + (i-1)*100,
			MSPDir:   fmt.Sprintf("/crypto/orderer%d-%s/msp", i, r),
			SignCert: fmt.Sprintf("/crypto/orderer%d-%s/cert.pem", i, r),
		}
	}
	return Party{
		ID: i, Host: "orderer.localhost",
		CACerts:    []string{"/crypto/ca.pem"},
		TLSCACerts: []string{"/crypto/tlsca.pem"},
		MSPID:      "OrdererMSP",
		TLSDir:     fmt.Sprintf("/crypto/orderer%d/tls", i),
		Nodes:      nodes,
	}
}

func testParties(n int) []Party {
	parties := make([]Party, 0, n)
	for i := 1; i <= n; i++ {
		parties = append(parties, testParty(i))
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

func section(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	s, ok := m[key].(map[string]any)
	require.True(t, ok, "no section %s in %v", key, m)
	return s
}

func TestSharedConfigYAML(t *testing.T) {
	t.Parallel()

	roleKeys := map[Role]string{RoleRouter: "RouterConfig", RoleAssembler: "AssemblerConfig", RoleConsenter: "ConsenterConfig"}

	t.Run("every node of a party has its own port and signing identity", func(t *testing.T) {
		t.Parallel()
		parties, ok := parse(t, testParties(4))["Parties"].([]any)
		require.True(t, ok)
		require.Len(t, parties, 4)

		for i, raw := range parties {
			p, ok := raw.(map[string]any)
			require.True(t, ok)
			require.Equal(t, i+1, p["PartyID"])

			batchers, ok := p["BatchersConfig"].([]any)
			require.True(t, ok)
			require.Len(t, batchers, 1, "the image starts one batcher per party")
			b, ok := batchers[0].(map[string]any)
			require.True(t, ok)
			require.Equal(t, 1, b["ShardID"])

			entries := map[Role]map[string]any{RoleBatcher: b}
			for r, key := range roleKeys {
				entries[r] = section(t, p, key)
			}
			for r, entry := range entries {
				require.Equal(t, testPorts[r]+i*100, entry["Port"], "%s of party %d", r, i+1)
				require.Equal(t, "orderer.localhost", entry["Host"])
				require.Equal(t, fmt.Sprintf("/crypto/orderer%d-%s/cert.pem", i+1, r), entry["SignCert"])
				tlsCert := fmt.Sprintf("/crypto/orderer%d/tls/server.crt", i+1)
				require.Equal(t, tlsCert, entry["ServerTLSCert"], "%s shares the party's TLS certificate", r)
				require.Equal(t, tlsCert, entry["ClientTLSCert"], "%s shares the party's TLS certificate", r)
			}
		}
	})

	t.Run("MaxPartyID is a key of its own, not one of the batching options", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, 4, parse(t, testParties(4))["MaxPartyID"])
	})

	t.Run("SmartBFT has every field, under the lowercase keys the orderer reads", func(t *testing.T) {
		t.Parallel()
		got := parse(t, testParties(4))
		smartbft := section(t, section(t, got, "Consensus"), "SmartBFT")

		for _, key := range []string{
			"requestbatchmaxcount", "requestbatchmaxbytes", "requestbatchmaxinterval",
			"incomingmessagebuffersize", "requestpoolsize", "requestforwardtimeout",
			"requestcomplaintimeout", "requestautoremovetimeout", "viewchangeresendinterval",
			"viewchangetimeout", "leaderheartbeattimeout", "leaderheartbeatcount",
			"numofticksbehindbeforesyncing", "collecttimeout", "synconstart",
			"speedupviewchange", "leaderrotation", "decisionsperleader", "requestmaxbytes",
			"requestpoolsubmittimeout",
		} {
			require.Contains(t, smartbft, key)
		}
		require.Equal(t, true, smartbft["synconstart"], "a restarted consenter catches up at once")

		batching := section(t, got, "Batching")
		require.GreaterOrEqual(t, smartbft["requestmaxbytes"], batching["RequestMaxBytes"],
			"a node rejects a SmartBFT request limit below the batching one")
		require.LessOrEqual(t, smartbft["requestmaxbytes"], smartbft["requestbatchmaxbytes"])
	})

	t.Run("the batching section carries values", func(t *testing.T) {
		// The orderer applies no defaults to the shared configuration, and rejects a
		// zero batch timeout or request size when it validates the bootstrap block.
		t.Parallel()
		batching := section(t, parse(t, testParties(4)), "Batching")
		require.Equal(t, 1048576, batching["RequestMaxBytes"])
		require.Equal(t, "500ms", section(t, batching, "BatchTimeouts")["BatchCreationTimeout"])

		size := section(t, batching, "BatchSize")
		require.Equal(t, AbsoluteMaxBytes, size["AbsoluteMaxBytes"])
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

	t.Run("a party needs all four roles", func(t *testing.T) {
		t.Parallel()
		p := testParty(1)
		delete(p.Nodes, RoleBatcher)
		_, err := SharedConfigYAML([]Party{p})
		require.ErrorContains(t, err, "has no batcher")
	})
}
