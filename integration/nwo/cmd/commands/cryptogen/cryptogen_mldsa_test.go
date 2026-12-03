/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package cryptogen

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/cmd/commands/cryptogen/csp"
)

// writeConfigFile writes contents to a fresh temp file and returns its path.
func writeConfigFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "crypto-config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	return path
}

// withGenConfigFile points the package-level genConfigFile at path for the
// duration of the test, restoring the previous value afterwards.
func withGenConfigFile(t *testing.T, path string) {
	t.Helper()
	orig := genConfigFile
	genConfigFile = path
	t.Cleanup(func() { genConfigFile = orig })
}

func TestGetConfigRejectsUnknownPeerPublicKeyAlgorithm(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Specs:
      - Hostname: peer0
        PublicKeyAlgorithm: foo
`))

	_, err := getConfig()
	require.Error(t, err)
	require.ErrorContains(t, err, "foo")
	require.ErrorContains(t, err, csp.ECDSA)
	require.ErrorContains(t, err, csp.MLDSA44)
	require.ErrorContains(t, err, csp.MLDSA65)
	require.ErrorContains(t, err, csp.MLDSA87)
}

func TestGetConfigAcceptsKnownPeerPublicKeyAlgorithms(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Specs:
      - Hostname: peer0
        PublicKeyAlgorithm: mldsa65
      - Hostname: peer1
`))

	config, err := getConfig()
	require.NoError(t, err)
	require.Len(t, config.PeerOrgs, 1)
	require.Len(t, config.PeerOrgs[0].Specs, 2)
	require.Equal(t, csp.MLDSA65, config.PeerOrgs[0].Specs[0].PublicKeyAlgorithm)
	require.Empty(t, config.PeerOrgs[0].Specs[1].PublicKeyAlgorithm)
}

// TestGeneratePeerOrgMixedPublicKeyAlgorithms drives a config with one peer
// spec at PublicKeyAlgorithm: mldsa65 and one without, through the same path
// generate() uses (getConfig, renderOrgSpec, generatePeerOrg), and checks
// that the first peer's signing cert is ML-DSA and the second's is ECDSA.
func TestGeneratePeerOrgMixedPublicKeyAlgorithms(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Specs:
      - Hostname: peer0
        PublicKeyAlgorithm: mldsa65
      - Hostname: peer1
`))

	config, err := getConfig()
	require.NoError(t, err)
	require.Len(t, config.PeerOrgs, 1)

	orgSpec := &config.PeerOrgs[0]
	require.NoError(t, renderOrgSpec(orgSpec, "peer"))

	baseDir := t.TempDir()
	generatePeerOrg(baseDir, *orgSpec)

	peersDir := filepath.Join(baseDir, "peerOrganizations", orgSpec.Domain, "peers")
	peer0Cert := loadSignCert(t, peersDir, "peer0.org1.example.com")
	require.Equal(t, x509.MLDSA, peer0Cert.PublicKeyAlgorithm, "peer0 should have an ML-DSA signing identity")

	peer1Cert := loadSignCert(t, peersDir, "peer1.org1.example.com")
	require.Equal(t, x509.ECDSA, peer1Cert.PublicKeyAlgorithm, "peer1 should have an ECDSA signing identity")
}

func loadSignCert(t *testing.T, peersDir, commonName string) *x509.Certificate {
	t.Helper()
	path := filepath.Join(peersDir, commonName, "msp", "signcerts", commonName+"-cert.pem")
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "failed to read signing cert at %s", path)
	block, _ := pem.Decode(raw)
	require.NotNil(t, block, "expected PEM content in %s", path)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err, "failed to parse certificate in %s", path)
	return cert
}
