/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sig_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func parseCert(tb testing.TB, certPEM []byte) *x509.Certificate {
	tb.Helper()

	block, _ := pem.Decode(certPEM)
	require.NotNil(tb, block)

	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(tb, err)
	return cert
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	for _, alg := range []string{sigtest.ECDSA, sigtest.ECDSAP384, sigtest.ECDSAP521, sigtest.MLDSA44, sigtest.MLDSA65, sigtest.MLDSA87} {
		t.Run(alg, func(t *testing.T) {
			t.Parallel()

			certPEM, keyPEM := sigtest.NewKeyPair(t, alg)
			cert := parseCert(t, certPEM)

			s, err := sig.NewSigner(keyPEM)
			require.NoError(t, err)
			v, err := sig.NewVerifier(cert.PublicKey)
			require.NoError(t, err)

			msg := []byte("fsc round trip " + alg)
			signature, err := s.Sign(msg)
			require.NoError(t, err)
			require.NoError(t, v.Verify(msg, signature))

			tampered := append([]byte{}, msg...)
			tampered[0] ^= 0xFF
			require.Error(t, v.Verify(tampered, signature))
		})
	}
}

func TestMLDSAInterop(t *testing.T) {
	t.Parallel()

	for _, alg := range []string{sigtest.MLDSA44, sigtest.MLDSA65, sigtest.MLDSA87} {
		t.Run(alg, func(t *testing.T) {
			t.Parallel()

			_, keyPEM := sigtest.NewKeyPair(t, alg)
			block, _ := pem.Decode(keyPEM)
			require.NotNil(t, block)
			rawKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			require.NoError(t, err)
			sk, ok := rawKey.(*mldsa.PrivateKey)
			require.True(t, ok)

			msg := []byte("mldsa interop " + alg)

			// A signature from NewSigner verifies with crypto/mldsa directly.
			s, err := sig.NewSigner(keyPEM)
			require.NoError(t, err)
			signature, err := s.Sign(msg)
			require.NoError(t, err)
			require.NoError(t, mldsa.Verify(sk.PublicKey(), msg, signature, nil))

			// NewVerifier accepts a signature produced directly with crypto/mldsa.
			v, err := sig.NewVerifier(sk.PublicKey())
			require.NoError(t, err)
			nativeSig, err := sk.Sign(rand.Reader, msg, nil)
			require.NoError(t, err)
			require.NoError(t, v.Verify(msg, nativeSig))
		})
	}
}

func TestMLDSAEmptyMessage(t *testing.T) {
	t.Parallel()

	// ECDSA hashes the message first, so an empty message is still a
	// non-empty digest and BCCSP accepts it.
	_, ecdsaKeyPEM := sigtest.NewKeyPair(t, sigtest.ECDSA)
	ecdsaSigner, err := sig.NewSigner(ecdsaKeyPEM)
	require.NoError(t, err)
	_, err = ecdsaSigner.Sign([]byte{})
	require.NoError(t, err)

	// ML-DSA passes the message through unchanged, so an empty message is
	// an empty digest and BCCSP rejects it.
	_, mldsaKeyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)
	mldsaSigner, err := sig.NewSigner(mldsaKeyPEM)
	require.NoError(t, err)
	_, err = mldsaSigner.Sign([]byte{})
	require.Error(t, err)
}

func TestUnsupportedKeys(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.Ed25519)

	_, err := sig.NewSigner(keyPEM)
	require.ErrorContains(t, err, "ed25519")

	cert := parseCert(t, certPEM)
	_, ok := cert.PublicKey.(ed25519.PublicKey)
	require.True(t, ok)

	_, err = sig.NewVerifier(cert.PublicKey)
	require.ErrorContains(t, err, "ed25519")
}

func TestBadPEM(t *testing.T) {
	t.Parallel()

	_, err := sig.NewSigner(nil)
	require.Error(t, err)

	_, err = sig.NewSigner([]byte("junk"))
	require.Error(t, err)

	sk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalECPrivateKey(sk)
	require.NoError(t, err)
	sec1PEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})

	_, err = sig.NewSigner(sec1PEM)
	require.ErrorContains(t, err, "PKCS#8")
}
