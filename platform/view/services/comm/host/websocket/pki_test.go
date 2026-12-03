/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket_test

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/websocket"
)

// TestPublicKeyIDMatchesPeerIDFormula pins PKIDSynthesizer.PublicKeyID to
// base64(sha256(x509.MarshalPKIXPublicKey(pub))) for ECDSA and ML-DSA-65
// public keys. Together with the peerIDFromCertificate tests in package ws,
// this proves the server's peer ID and the PKID the comm layer computes
// agree, for either key type, without the two packages importing each other.
func TestPublicKeyIDMatchesPeerIDFormula(t *testing.T) {
	t.Parallel()

	for _, alg := range []string{signaturetest.ECDSA, signaturetest.MLDSA65} {
		t.Run(alg, func(t *testing.T) {
			t.Parallel()

			certPEM, _ := signaturetest.NewKeyPair(t, alg)
			cert := parsePKICert(t, certPEM)

			id, err := (websocket.PKIDSynthesizer{}).PublicKeyID(cert.PublicKey)
			require.NoError(t, err)
			require.Equal(t, expectedPKIDFormula(t, cert), string(id))
		})
	}
}

// TestPublicKeyIDUnsupported checks that a key type MarshalPKIXPublicKey
// does not support fails with an error.
func TestPublicKeyIDUnsupported(t *testing.T) {
	t.Parallel()

	_, err := (websocket.PKIDSynthesizer{}).PublicKeyID(struct{}{})
	require.Error(t, err)
}

func expectedPKIDFormula(t *testing.T, cert *x509.Certificate) string {
	t.Helper()

	marshaled, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	h := sha256.Sum256(marshaled)
	return base64.StdEncoding.EncodeToString(h[:])
}

func parsePKICert(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()

	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}
