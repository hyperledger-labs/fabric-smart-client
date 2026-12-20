/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package arma

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestLocalConfigYAML(t *testing.T) {
	t.Parallel()

	roleSections := map[Role]string{RoleRouter: "Router", RoleBatcher: "Batcher", RoleConsenter: "Consensus", RoleAssembler: "Assembler"}

	for _, r := range Roles() {
		t.Run(string(r), func(t *testing.T) {
			t.Parallel()
			p := testParty(2)
			raw, err := LocalConfigYAML(p, r, "/network/config-block.pb.bin")
			require.NoError(t, err)

			var got map[string]any
			require.NoError(t, yaml.Unmarshal(raw, &got), "%s", raw)
			require.Equal(t, 2, got["PartyID"])

			// The orderer infers the role from the one role section that is set.
			for other, key := range roleSections {
				if other == r {
					require.Contains(t, got, key)
				} else {
					require.NotContains(t, got, key)
				}
			}

			general := section(t, got, "General")
			require.Equal(t, p.Nodes[r].Port, general["ListenPort"])
			require.Equal(t, "/crypto/orderer2-"+string(r)+"/msp", general["LocalMSPDir"])
			require.Equal(t, "OrdererMSP", general["LocalMSPID"])
			require.Equal(t, "/network/config-block.pb.bin", section(t, general, "Bootstrap")["File"])
			tls := section(t, general, "TLS")
			require.Equal(t, "/crypto/orderer2/tls/server.crt", tls["Certificate"])
			require.Equal(t, r == RoleRouter || r == RoleAssembler, tls["ClientAuthRequired"])

			require.Equal(t, OperationsPort(p.Nodes[r].Port), section(t, got, "Operations")["ListenPort"])
		})
	}

	t.Run("healthcheck.sh finds the operations port", func(t *testing.T) {
		// The image's healthcheck reads the port with awk: a top-level Operations key
		// followed by an indented ListenPort line before the next top-level key.
		t.Parallel()
		raw, err := LocalConfigYAML(testParty(1), RoleRouter, "/b")
		require.NoError(t, err)

		var ops bool
		var port string
		for line := range strings.SplitSeq(string(raw), "\n") {
			switch {
			case line == "Operations:":
				ops = true
			case line != "" && line[0] != ' ':
				ops = false
			case ops && strings.Contains(line, "ListenPort:"):
				port = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "ListenPort:"))
			}
		}
		require.Equal(t, "16022", port)
	})

	t.Run("a restarted node runs the line run_all.sh started it with", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, "arma consensus --config=/tmp/arma-all-in-one/config/party3/local_config_consenter.yaml", CommandLine(3, RoleConsenter))
		require.Equal(t, "arma batcher --config=/tmp/arma-all-in-one/config/party1/local_config_batcher1.yaml", CommandLine(1, RoleBatcher))
	})

	t.Run("unknown role", func(t *testing.T) {
		t.Parallel()
		p := testParty(1)
		p.Nodes["sequencer"] = Node{Port: 1}
		_, err := LocalConfigYAML(p, "sequencer", "/b")
		require.ErrorContains(t, err, "unknown Arma role")
	})
}
