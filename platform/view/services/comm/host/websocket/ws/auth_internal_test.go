/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ws

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

// TestPeerIDFromCertificateECDSAUnchanged pins peerIDFromCertificate to
// base64(sha256(x509.MarshalPKIXPublicKey(pub))) for an ECDSA certificate.
func TestPeerIDFromCertificateECDSAUnchanged(t *testing.T) {
	t.Parallel()
	checkPeerIDFromCertificateFormula(t, signaturetest.ECDSA)
}

// TestPeerIDFromCertificateMLDSA65 pins peerIDFromCertificate to the same
// formula for an ML-DSA-65 certificate. Together with
// TestPublicKeyIDMatchesPeerIDFormula in the websocket package, this proves
// peerIDFromCertificate and PKIDSynthesizer.PublicKeyID agree for both key
// types, without ws and websocket importing each other in a cycle.
func TestPeerIDFromCertificateMLDSA65(t *testing.T) {
	t.Parallel()
	checkPeerIDFromCertificateFormula(t, signaturetest.MLDSA65)
}

func checkPeerIDFromCertificateFormula(t *testing.T, alg string) {
	t.Helper()

	certPEM, _ := signaturetest.NewKeyPair(t, alg)
	cert := parseCertPEM(t, certPEM)

	id, err := peerIDFromCertificate(cert)
	require.NoError(t, err)
	require.Equal(t, expectedPeerIDFormula(t, cert), id)
}

func expectedPeerIDFormula(t *testing.T, cert *x509.Certificate) string {
	t.Helper()

	marshaled, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	h := sha256.Sum256(marshaled)
	return base64.StdEncoding.EncodeToString(h[:])
}

func parseCertPEM(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()

	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}
