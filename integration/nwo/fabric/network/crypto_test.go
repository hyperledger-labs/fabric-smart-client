/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/onsi/gomega"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	nwocontext "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/context"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
)

// TestGenerateCryptoConfig_PublicKeyAlgorithm checks that an organization's
// PublicKeyAlgorithm and TLSPublicKeyAlgorithm land on its own peer specs,
// FSC nodes included, and on its Users block, and on no other organization's.
func TestGenerateCryptoConfig_PublicKeyAlgorithm(t *testing.T) { //nolint:paralleltest // the network asserts through the global gomega
	gomega.RegisterTestingT(t)

	topo := &topology.Topology{
		TopologyName: "default",
		TopologyType: "fabric",
		Driver:       "generic",
		Default:      true,
		Organizations: []*topology.Organization{
			{ID: "Org1", Name: "Org1", MSPID: "Org1MSP", Domain: "org1.example.com", PublicKeyAlgorithm: "mldsa65", TLSPublicKeyAlgorithm: "mldsa44", UserSpecs: []topology.UserSpec{{Name: "alice"}}, CA: &topology.CA{Hostname: "myca"}},
			{ID: "Org2", Name: "Org2", MSPID: "Org2MSP", Domain: "org2.example.com", UserSpecs: []topology.UserSpec{{Name: "bob"}}, CA: &topology.CA{Hostname: "myca"}},
		},
		Peers: []*topology.Peer{
			{Name: "peer0", Organization: "Org1", Type: topology.FabricPeer},
			{Name: "alice", Organization: "Org1", Type: topology.FSCPeer},
			{Name: "peer0", Organization: "Org2", Type: topology.FabricPeer},
			{Name: "bob", Organization: "Org2", Type: topology.FSCPeer},
		},
	}

	n := New(nwocontext.New(t.TempDir(), 0, nil), topo, nil, nil, "test-network")
	n.Templates = &topology.Templates{}
	for _, p := range topo.Peers {
		n.Context.SetHostByPeerID(n.Prefix, p.ID(), "127.0.0.1")
	}

	require.NoError(t, os.MkdirAll(filepath.Dir(n.CryptoConfigPath()), 0o755))
	n.GenerateCryptoConfig()
	raw, err := os.ReadFile(n.CryptoConfigPath())
	require.NoError(t, err)

	var conf struct {
		PeerOrgs []struct {
			Name string `yaml:"Name"`
			CA   struct {
				Hostname              string   `yaml:"Hostname"`
				SANS                  []string `yaml:"SANS"`
				PublicKeyAlgorithm    string   `yaml:"PublicKeyAlgorithm"`
				TLSPublicKeyAlgorithm string   `yaml:"TLSPublicKeyAlgorithm"`
			} `yaml:"CA"`
			Users struct {
				PublicKeyAlgorithm    string `yaml:"PublicKeyAlgorithm"`
				TLSPublicKeyAlgorithm string `yaml:"TLSPublicKeyAlgorithm"`
			} `yaml:"Users"`
			Specs []struct {
				Hostname              string `yaml:"Hostname"`
				PublicKeyAlgorithm    string `yaml:"PublicKeyAlgorithm"`
				TLSPublicKeyAlgorithm string `yaml:"TLSPublicKeyAlgorithm"`
			} `yaml:"Specs"`
		} `yaml:"PeerOrgs"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &conf), "crypto-config.yaml is not valid yaml:\n%s", raw)

	got := map[string]string{}
	for _, org := range conf.PeerOrgs {
		for _, spec := range org.Specs {
			got[org.Name+"/"+spec.Hostname] = spec.PublicKeyAlgorithm + "," + spec.TLSPublicKeyAlgorithm
		}
		got[org.Name+"/users"] = org.Users.PublicKeyAlgorithm + "," + org.Users.TLSPublicKeyAlgorithm
		got[org.Name+"/ca"] = org.CA.PublicKeyAlgorithm + "," + org.CA.TLSPublicKeyAlgorithm + "," + org.CA.Hostname + "," + strconv.Itoa(len(org.CA.SANS))
	}
	require.Equal(t, map[string]string{
		"Org1/peer0": "mldsa65,mldsa44", "Org1/alice": "mldsa65,mldsa44", "Org1/users": "mldsa65,mldsa44", "Org1/ca": "mldsa65,mldsa44,myca,5",
		"Org2/peer0": ",", "Org2/bob": ",", "Org2/users": ",", "Org2/ca": ",,myca,5",
	}, got)
}
