/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	nwocontext "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/context"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	fabricx_network "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabricx/network"
	xprotos "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/protos"
)

type mockOrdererConfig struct {
	ConsenterMSPIdentities []struct {
		MSPID  string `yaml:"msp-id"`
		MSPDir string `yaml:"msp-dir"`
	} `yaml:"consenter-msp-identities"`
}

// newOrdererNetwork builds a network whose orderer organization deliberately
// uses a non-default MSP id and domain, so that any hardcoded "OrdererMSP" or
// "example.com" shows up as a wrong path rather than an accidental match.
func newOrdererNetwork(t *testing.T) *fabricx_network.Network {
	t.Helper()

	topo := &topology.Topology{
		TopologyName: "default",
		TopologyType: "fabricx",
		Driver:       xprotos.Platform,
		Organizations: []*topology.Organization{{
			ID:     "OrdererOrg",
			Name:   "OrdererOrg",
			MSPID:  "CustomOrdererMSP",
			Domain: "orderers.example.org",
		}},
		Orderers: []*topology.Orderer{
			{Name: "orderer1", Organization: "OrdererOrg", Id: 1},
			{Name: "orderer2", Organization: "OrdererOrg", Id: 2},
		},
	}

	return fabricx_network.New(
		nwocontext.New(t.TempDir(), 0, nil), topo, nil, nil, "test-network", "Org1", "SC",
	)
}

func TestOrdererYAML(t *testing.T) {
	t.Parallel()

	raw := []byte(ordererYAML(ordererConsenters(newOrdererNetwork(t))))

	var conf mockOrdererConfig
	require.NoError(t, yaml.Unmarshal(raw, &conf), "SC_ORDERER_YAML is not valid yaml:\n%s", raw)
	var keys map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &keys))
	require.ElementsMatch(t, []string{"consenter-msp-identities"}, slices.Collect(maps.Keys(keys)),
		"SC_ORDERER_YAML holds only what the SC_ORDERER_* variables cannot carry")

	require.Equal(t, []struct {
		MSPID  string `yaml:"msp-id"`
		MSPDir string `yaml:"msp-dir"`
	}{
		{
			MSPID:  "CustomOrdererMSP",
			MSPDir: "/root/artifacts/crypto/ordererOrganizations/orderers.example.org/orderers/orderer1.orderers.example.org/msp",
		},
		{
			MSPID:  "CustomOrdererMSP",
			MSPDir: "/root/artifacts/crypto/ordererOrganizations/orderers.example.org/orderers/orderer2.orderers.example.org/msp",
		},
	}, conf.ConsenterMSPIdentities)
}
