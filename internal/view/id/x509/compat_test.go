/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509_test

import (
	"crypto/ecdsa"
	stdx509 "crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"

	idecdsa "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/ecdsa"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func parseCert(tb testing.TB, certPEM []byte) *stdx509.Certificate {
	tb.Helper()

	block, _ := pem.Decode(certPEM)
	require.NotNil(tb, block)

	cert, err := stdx509.ParseCertificate(block.Bytes)
	require.NoError(tb, err)
	return cert
}

// TestECDSACompatibility checks that sig.NewSigner and
// sig.NewVerifier (platform/view/services/sig) stay
// byte-compatible with the pre-existing ECDSA signer and verifier in
// internal/view/id/ecdsa and internal/view/id/x509.
func TestECDSACompatibility(t *testing.T) {
	t.Parallel()

	for _, alg := range []string{sigtest.ECDSA, sigtest.ECDSAP384, sigtest.ECDSAP521} {
		t.Run(alg, func(t *testing.T) {
			t.Parallel()

			certPEM, keyPEM := sigtest.NewKeyPair(t, alg)
			cert := parseCert(t, certPEM)
			pk, ok := cert.PublicKey.(*ecdsa.PublicKey)
			require.True(t, ok)

			block, _ := pem.Decode(keyPEM)
			require.NotNil(t, block)
			rawKey, err := stdx509.ParsePKCS8PrivateKey(block.Bytes)
			require.NoError(t, err)
			sk, ok := rawKey.(*ecdsa.PrivateKey)
			require.True(t, ok)

			msg := []byte("ecdsa compatibility " + alg)

			// A new signature verifies with the old view verifier.
			newSigner, err := sig.NewSigner(keyPEM)
			require.NoError(t, err)
			newSig, err := newSigner.Sign(msg)
			require.NoError(t, err)
			require.NoError(t, x509.NewVerifier(pk).Verify(msg, newSig))

			// A signature from the old signer verifies with the new verifier.
			oldSigner := &idecdsa.Signer{PrivateKey: sk}
			oldSig, err := oldSigner.Sign(msg)
			require.NoError(t, err)
			newVerifier, err := sig.NewVerifier(pk)
			require.NoError(t, err)
			require.NoError(t, newVerifier.Verify(msg, oldSig))

			// A high-S variant of a valid signature is rejected.
			var signature struct{ R, S *big.Int }
			_, err = asn1.Unmarshal(newSig, &signature)
			require.NoError(t, err)
			signature.S = new(big.Int).Sub(pk.Curve.Params().N, signature.S)
			highS, err := asn1.Marshal(signature)
			require.NoError(t, err)
			require.ErrorContains(t, newVerifier.Verify(msg, highS), "Invalid S")
		})
	}
}
