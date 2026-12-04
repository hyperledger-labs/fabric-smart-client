/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package signaturetest generates key pairs for tests of the signature
// package and of the code layered on it (node identity, the view
// deserializer, websocket peer IDs, gRPC and MSP).
package signaturetest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

// Algorithm names accepted by NewKeyPair.
const (
	ECDSA     = "ecdsa"
	ECDSAP384 = "ecdsa-p384"
	ECDSAP521 = "ecdsa-p521"
	MLDSA44   = "mldsa44"
	MLDSA65   = "mldsa65"
	MLDSA87   = "mldsa87"
	Ed25519   = "ed25519"
)

// NewKeyPair generates a key pair for alg (ECDSA, ECDSAP384, MLDSA44,
// MLDSA65, MLDSA87 or Ed25519), wraps the public key in a self-signed
// certificate, and returns the certificate and the private key, both PEM
// encoded; the private key is PKCS#8. It fails the test on error.
func NewKeyPair(tb testing.TB, alg string) (certPEM, keyPEM []byte) {
	tb.Helper()

	priv := generateKey(tb, alg)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "signaturetest"},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, priv.Public(), priv)
	require.NoError(tb, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(tb, err)

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

func generateKey(tb testing.TB, alg string) crypto.Signer {
	tb.Helper()

	var (
		priv crypto.Signer
		err  error
	)
	switch alg {
	case ECDSA:
		priv, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case ECDSAP384:
		priv, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	case ECDSAP521:
		priv, err = ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	case MLDSA44:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA44())
	case MLDSA65:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA65())
	case MLDSA87:
		priv, err = mldsa.GenerateKey(mldsa.MLDSA87())
	case Ed25519:
		_, sk, genErr := ed25519.GenerateKey(rand.Reader)
		priv, err = sk, genErr
	default:
		tb.Fatalf("signaturetest: unsupported algorithm %q", alg)
	}
	require.NoError(tb, err)

	return priv
}
