/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"bytes"
	"testing"
	"text/template"

	"github.com/onsi/gomega"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	nwocontext "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/context"
	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
)

// renderCryptoTemplate runs the crypto-config template the same way
// Platform.GenerateCryptoConfig does, against a platform built from topology.
func renderCryptoTemplate(t *testing.T, topology *Topology) string {
	t.Helper()

	p := NewPlatform(nwocontext.New(t.TempDir(), 20000, nil), topology, nil)

	tpl, err := template.New("crypto").Parse(nwonode.DefaultCryptoTemplate)
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, tpl.Execute(&buf, p))
	return buf.String()
}

type cryptoConfig struct {
	PeerOrgs []struct {
		Specs []struct {
			Hostname           string `yaml:"Hostname"`
			PublicKeyAlgorithm string `yaml:"PublicKeyAlgorithm"`
		} `yaml:"Specs"`
	} `yaml:"PeerOrgs"`
}

func specsByHostname(t *testing.T, crypto string) map[string]string {
	t.Helper()

	var cfg cryptoConfig
	require.NoError(t, yaml.Unmarshal([]byte(crypto), &cfg))
	require.Len(t, cfg.PeerOrgs, 1)

	byHostname := map[string]string{}
	for _, spec := range cfg.PeerOrgs[0].Specs {
		byHostname[spec.Hostname] = spec.PublicKeyAlgorithm
	}
	return byHostname
}

// TestCryptoTemplate_PublicKeyAlgorithm checks that WithPublicKeyAlgorithm emits
// PublicKeyAlgorithm under its node's peer spec only, leaving other nodes' specs unchanged.
func TestCryptoTemplate_PublicKeyAlgorithm(t *testing.T) { //nolint:paralleltest // the platform asserts through the global gomega
	gomega.RegisterTestingT(t)

	topology := NewTopology()
	topology.AddNodeByName("alice").AddOptions(WithPublicKeyAlgorithm("mldsa65"))
	topology.AddNodeByName("bob")

	specs := specsByHostname(t, renderCryptoTemplate(t, topology))
	require.Equal(t, map[string]string{"alice": "mldsa65", "bob": ""}, specs)
}

// TestCryptoTemplate_PublicKeyAlgorithmDefaultUnchanged checks that a topology with no node
// using WithPublicKeyAlgorithm renders no PublicKeyAlgorithm line at all, so default output
// stays byte-identical.
func TestCryptoTemplate_PublicKeyAlgorithmDefaultUnchanged(t *testing.T) { //nolint:paralleltest // the platform asserts through the global gomega
	gomega.RegisterTestingT(t)

	topology := NewTopology()
	topology.AddNodeByName("alice")

	require.NotContains(t, renderCryptoTemplate(t, topology), "PublicKeyAlgorithm")
}
