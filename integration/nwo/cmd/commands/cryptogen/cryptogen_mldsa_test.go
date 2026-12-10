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

func TestGetConfigRejectsUnknownUserPublicKeyAlgorithm(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Users:
      Specs:
        - Name: alice
          PublicKeyAlgorithm: foo
`))

	_, err := getConfig()
	require.ErrorContains(t, err, "foo")
	require.ErrorContains(t, err, "alice")
}

func TestGetConfigRejectsMLDSAWithHSM(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Users:
      PublicKeyAlgorithm: mldsa65
      Specs:
        - Name: alice
          HSM: true
`))

	_, err := getConfig()
	require.ErrorContains(t, err, "not supported with HSM")
	require.ErrorContains(t, err, "alice")
}

func TestGetConfigRejectsUnknownTLSPublicKeyAlgorithm(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    Users:
      TLSPublicKeyAlgorithm: bar
`))

	_, err := getConfig()
	require.ErrorContains(t, err, `unsupported TLSPublicKeyAlgorithm "bar"`)
}

// TestGeneratePeerOrgUserPublicKeyAlgorithms checks that Users.PublicKeyAlgorithm
// and Users.TLSPublicKeyAlgorithm reach every user, the Admin included, that a
// named user spec can override the signing algorithm, and that a peer spec's
// TLSPublicKeyAlgorithm sets its TLS key.
func TestGeneratePeerOrgUserPublicKeyAlgorithms(t *testing.T) { //nolint:paralleltest // mutates the package-level genConfigFile
	withGenConfigFile(t, writeConfigFile(t, `
PeerOrgs:
  - Name: Org1
    Domain: org1.example.com
    CA:
      PublicKeyAlgorithm: mldsa44
    Specs:
      - Hostname: peer0
        TLSPublicKeyAlgorithm: mldsa65
      - Hostname: peer1
    Users:
      PublicKeyAlgorithm: mldsa65
      TLSPublicKeyAlgorithm: mldsa65
      Specs:
        - Name: alice
        - Name: bob
          PublicKeyAlgorithm: ecdsa
`))

	config, err := getConfig()
	require.NoError(t, err)
	orgSpec := &config.PeerOrgs[0]
	require.NoError(t, renderOrgSpec(orgSpec, "peer"))

	baseDir := t.TempDir()
	generatePeerOrg(baseDir, *orgSpec)

	orgDir := filepath.Join(baseDir, "peerOrganizations", orgSpec.Domain)
	usersDir := filepath.Join(orgDir, "users")
	require.Equal(t, x509.MLDSA, loadSignCert(t, usersDir, "alice@org1.example.com").PublicKeyAlgorithm)
	require.Equal(t, x509.ECDSA, loadSignCert(t, usersDir, "bob@org1.example.com").PublicKeyAlgorithm)
	require.Equal(t, x509.MLDSA, loadSignCert(t, usersDir, "Admin@org1.example.com").PublicKeyAlgorithm)
	// The ML-DSA signing CA issues ML-DSA and ECDSA members alike.
	signCA := loadCert(t, filepath.Join(orgDir, "ca", "ca.org1.example.com-cert.pem"))
	require.Equal(t, x509.MLDSA, signCA.PublicKeyAlgorithm)
	for _, user := range []string{"alice", "bob"} {
		require.NoError(t, loadSignCert(t, usersDir, user+"@org1.example.com").CheckSignatureFrom(signCA), user)
	}
	// The ML-DSA TLS certificates are issued by the org's ECDSA TLS CA.
	tlsCA := loadCert(t, filepath.Join(orgDir, "tlsca", "tlsca.org1.example.com-cert.pem"))
	require.Equal(t, x509.ECDSA, tlsCA.PublicKeyAlgorithm)
	for _, user := range []string{"alice", "bob", "Admin"} {
		cert := loadCert(t, filepath.Join(usersDir, user+"@org1.example.com", "tls", "client.crt"))
		require.Equal(t, x509.MLDSA, cert.PublicKeyAlgorithm, user)
		require.NoError(t, cert.CheckSignatureFrom(tlsCA), user)
	}

	peersDir := filepath.Join(orgDir, "peers")
	require.Equal(t, x509.ECDSA, loadSignCert(t, peersDir, "peer0.org1.example.com").PublicKeyAlgorithm)
	peer0TLS := loadCert(t, filepath.Join(peersDir, "peer0.org1.example.com", "tls", "server.crt"))
	require.Equal(t, x509.MLDSA, peer0TLS.PublicKeyAlgorithm)
	require.NoError(t, peer0TLS.CheckSignatureFrom(tlsCA))
	require.Equal(t, x509.ECDSA, loadCert(t, filepath.Join(peersDir, "peer1.org1.example.com", "tls", "server.crt")).PublicKeyAlgorithm)
}

func loadSignCert(t *testing.T, peersDir, commonName string) *x509.Certificate {
	t.Helper()
	return loadCert(t, filepath.Join(peersDir, commonName, "msp", "signcerts", commonName+"-cert.pem"))
}

func loadCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "failed to read cert at %s", path)
	block, _ := pem.Decode(raw)
	require.NotNil(t, block, "expected PEM content in %s", path)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err, "failed to parse certificate in %s", path)
	return cert
}
