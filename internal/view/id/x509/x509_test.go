/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	stdx509 "crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func TestPemDecodeCert(t *testing.T) {
	t.Parallel()

	_, certPEM, _, _ := newTestMaterial(t, "alice")

	cert, err := PemDecodeCert(certPEM)
	require.NoError(t, err)
	require.Equal(t, "alice", cert.Subject.CommonName)

	_, err = PemDecodeCert([]byte("not pem"))
	require.EqualError(t, err, "bytes are not PEM encoded")

	wrongType := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("abc")})
	_, err = PemDecodeCert(wrongType)
	require.EqualError(t, err, "bad type PUBLIC KEY, expected 'CERTIFICATE")
}

func TestPemDecodeKey(t *testing.T) {
	t.Parallel()

	privateKey, certPEM, publicKeyPEM, privateKeyPEM := newTestMaterial(t, "bob")
	testMessage := []byte("test message for verification")
	signature := signMessage(t, privateKeyPEM, testMessage)

	key, err := PemDecodeKey(privateKeyPEM)
	require.NoError(t, err)
	privateKeyOut, ok := key.(*ecdsa.PrivateKey)
	require.True(t, ok)
	require.True(t, privateKey.Equal(privateKeyOut))

	key, err = PemDecodeKey(publicKeyPEM)
	require.NoError(t, err)
	publicKeyOut, ok := key.(*ecdsa.PublicKey)
	require.True(t, ok)
	require.True(t, privateKey.PublicKey.Equal(publicKeyOut))
	verifier, err := sig.NewVerifier(publicKeyOut)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(testMessage, signature), "public key extracted from PEM should verify signatures")

	key, err = PemDecodeKey(certPEM)
	require.NoError(t, err)
	publicKeyOut, ok = key.(*ecdsa.PublicKey)
	require.True(t, ok)
	require.True(t, privateKey.PublicKey.Equal(publicKeyOut))
	verifier, err = sig.NewVerifier(publicKeyOut)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(testMessage, signature), "public key extracted from certificate should verify signatures")
}

func TestPemDecodeKey_Errors(t *testing.T) {
	t.Parallel()

	_, err := PemDecodeKey([]byte("not pem"))
	require.EqualError(t, err, "bytes are not PEM encoded")

	for _, tc := range []struct {
		blockType string
		err       string
	}{
		{"RSA PRIVATE KEY", "bad key type RSA PRIVATE KEY"},
		{"PRIVATE KEY", "pem bytes are not PKCS8 encoded"},
		{"PUBLIC KEY", "pem bytes are not PKIX encoded"},
		{"CERTIFICATE", "pem bytes are not cert encoded"},
	} {
		_, err := PemDecodeKey(pem.EncodeToMemory(&pem.Block{Type: tc.blockType, Bytes: []byte("bad data")}))
		require.ErrorContains(t, err, tc.err, tc.blockType)
	}
}

func TestDeserializer(t *testing.T) {
	t.Parallel()

	_, certPEM, publicKeyPEM, privateKeyPEM := newTestMaterial(t, "charlie")
	message := []byte("hello world")
	signature := signMessage(t, privateKeyPEM, message)

	deserializer := &Deserializer{}
	decodedVerifier, err := deserializer.DeserializeVerifier(publicKeyPEM)
	require.NoError(t, err)
	require.NoError(t, decodedVerifier.Verify(message, signature))
	require.Error(t, decodedVerifier.Verify([]byte("different"), signature))

	info, err := deserializer.Info(certPEM, nil)
	require.NoError(t, err)
	require.Contains(t, info, "X509: [")
	require.Contains(t, info, "][charlie]")
	require.Contains(t, info, view.Identity(certPEM).UniqueID())

	_, err = deserializer.DeserializeVerifier([]byte("not pem"))
	require.ErrorContains(t, err, "failed parsing received public key")

	_, err = deserializer.DeserializeSigner(certPEM)
	require.EqualError(t, err, "not supported")
}

func newTestMaterial(t *testing.T, commonName string) (key *ecdsa.PrivateKey, cert, pubKeyPEM, privKeyPEM []byte) {
	t.Helper()

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &stdx509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: commonName,
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              stdx509.KeyUsageDigitalSignature | stdx509.KeyUsageCertSign,
		ExtKeyUsage:           []stdx509.ExtKeyUsage{stdx509.ExtKeyUsageClientAuth, stdx509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := stdx509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	require.NoError(t, err)

	privateKeyDER, err := stdx509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)

	publicKeyDER, err := stdx509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	require.NoError(t, err)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	publicKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKeyDER})
	privateKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKeyDER})

	return privateKey, certPEM, publicKeyPEM, privateKeyPEM
}

func signMessage(t *testing.T, privateKeyPEM, message []byte) []byte {
	t.Helper()

	signer, err := sig.NewSigner(privateKeyPEM)
	require.NoError(t, err)
	signature, err := signer.Sign(message)
	require.NoError(t, err)
	return signature
}
