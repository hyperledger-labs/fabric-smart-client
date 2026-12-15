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
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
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

// TestECDSAInterop pins sig's ECDSA to crypto/ecdsa: a signature from NewSigner is a low-S
// DER (r, s) over sha256(message) that ecdsa.Verify accepts, NewVerifier accepts a low-S
// signature made with crypto/ecdsa, and rejects its high-S twin, which is just as valid to
// crypto/ecdsa but malleable.
func TestECDSAInterop(t *testing.T) {
	t.Parallel()

	type derSignature struct{ R, S *big.Int }
	der := func(t *testing.T, r, s *big.Int) []byte {
		t.Helper()
		raw, err := asn1.Marshal(derSignature{r, s})
		require.NoError(t, err)
		return raw
	}

	for name, curve := range map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384(), "P-521": elliptic.P521()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sk, err := ecdsa.GenerateKey(curve, rand.Reader)
			require.NoError(t, err)
			raw, err := x509.MarshalPKCS8PrivateKey(sk)
			require.NoError(t, err)
			keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
			msg := []byte("ecdsa interop " + name)
			digest := sha256.Sum256(msg)
			n := curve.Params().N
			halfN := new(big.Int).Rsh(n, 1)

			// A signature from NewSigner is low-S and verifies with crypto/ecdsa directly.
			// A raw ECDSA signature is low-S half of the time, so one signature would
			// not catch a signer that stopped normalizing.
			signer, err := sig.NewSigner(keyPEM)
			require.NoError(t, err)
			for range 16 {
				signature, err := signer.Sign(msg)
				require.NoError(t, err)
				var parsed derSignature
				rest, err := asn1.Unmarshal(signature, &parsed)
				require.NoError(t, err)
				require.Empty(t, rest)
				require.LessOrEqual(t, parsed.S.Cmp(halfN), 0, "NewSigner signs low-S")
				require.True(t, ecdsa.Verify(&sk.PublicKey, digest[:], parsed.R, parsed.S))
			}

			// NewVerifier accepts a crypto/ecdsa signature normalized to low-S.
			v, err := sig.NewVerifier(&sk.PublicKey)
			require.NoError(t, err)
			r, sNative, err := ecdsa.Sign(rand.Reader, sk, digest[:])
			require.NoError(t, err)
			if sNative.Cmp(halfN) > 0 {
				sNative.Sub(n, sNative)
			}
			require.NoError(t, v.Verify(msg, der(t, r, sNative)))

			// Its high-S twin verifies with crypto/ecdsa but NewVerifier rejects it.
			high := new(big.Int).Sub(n, sNative)
			require.True(t, ecdsa.Verify(&sk.PublicKey, digest[:], r, high))
			require.ErrorContains(t, v.Verify(msg, der(t, r, high)), "Invalid S")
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
