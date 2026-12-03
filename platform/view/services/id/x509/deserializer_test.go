/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	stdx509 "crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

func TestDeserializeVerifierMLDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)

	signer, err := signature.NewSigner(keyPEM)
	require.NoError(t, err)
	msg := []byte("mldsa deserializer")
	sig, err := signer.Sign(msg)
	require.NoError(t, err)

	deserializer := &Deserializer{}

	// A certificate PEM.
	verifier, err := deserializer.DeserializeVerifier(certPEM)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sig))

	// A PUBLIC KEY PEM built from the certificate's key.
	cert := parseTestCert(t, certPEM)
	pubDER, err := stdx509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	verifier, err = deserializer.DeserializeVerifier(pubPEM)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sig))
}

func TestDeserializeVerifierEd25519(t *testing.T) {
	t.Parallel()

	certPEM, _ := signaturetest.NewKeyPair(t, signaturetest.Ed25519)

	deserializer := &Deserializer{}
	_, err := deserializer.DeserializeVerifier(certPEM)
	require.Error(t, err)
}

func parseTestCert(t *testing.T, certPEM []byte) *stdx509.Certificate {
	t.Helper()

	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := stdx509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}
