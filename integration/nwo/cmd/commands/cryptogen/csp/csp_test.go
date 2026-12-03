/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package csp_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/cmd/commands/cryptogen/csp"
)

func TestLoadPrivateKey(t *testing.T) {
	t.Parallel()
	testDir := t.TempDir()
	priv, err := csp.GeneratePrivateKey(testDir, csp.ECDSA)
	require.NoError(t, err, "Failed to generate private key")
	pkFile := filepath.Join(testDir, "priv_sk")
	require.True(t, checkForFile(pkFile), "Expected to find private key file")
	loadedPriv, err := csp.LoadPrivateKey(testDir)
	require.NoError(t, err, "Failed to load private key")
	require.NotNil(t, loadedPriv, "Should have returned a crypto.Signer")
	require.Equal(t, priv, loadedPriv, "Expected private keys to match")
}

func TestGeneratePrivateKeyDefaultIsECDSA(t *testing.T) {
	t.Parallel()
	testDir := t.TempDir()
	signer, err := csp.GeneratePrivateKey(testDir, "")
	require.NoError(t, err, "Failed to generate private key")
	_, ok := signer.Public().(*ecdsa.PublicKey)
	require.True(t, ok, "Expected an ECDSA public key for the default algorithm")
}

func TestGenerateAndLoadPrivateKeyMLDSA65(t *testing.T) {
	t.Parallel()
	testDir := t.TempDir()
	signer, err := csp.GeneratePrivateKey(testDir, csp.MLDSA65)
	require.NoError(t, err, "Failed to generate ML-DSA private key")
	_, ok := signer.(*mldsa.PrivateKey)
	require.True(t, ok, "Expected GeneratePrivateKey to return an *mldsa.PrivateKey for MLDSA65")

	loadedSigner, err := csp.LoadPrivateKey(testDir)
	require.NoError(t, err, "Failed to load ML-DSA private key")
	loadedPriv, ok := loadedSigner.(*mldsa.PrivateKey)
	require.True(t, ok, "Expected LoadPrivateKey to return an *mldsa.PrivateKey")
	require.True(t, loadedPriv.Equal(signer), "Expected loaded ML-DSA private key to match the generated one")
}

func TestGeneratePrivateKeyUnsupportedAlgorithm(t *testing.T) {
	t.Parallel()
	testDir := t.TempDir()
	_, err := csp.GeneratePrivateKey(testDir, "rsa")
	require.Error(t, err)
	require.ErrorContains(t, err, "rsa")
	require.ErrorContains(t, err, csp.ECDSA)
	require.ErrorContains(t, err, csp.MLDSA65)
}

func TestLoadPrivateKey_BadPEM(t *testing.T) { //nolint:tparallel
	t.Parallel()
	testDir := t.TempDir()
	badPEMFile := filepath.Join(testDir, "badpem_sk")

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err, "Failed to generate RSA key")

	pkcs8Encoded, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	require.NoError(t, err, "Failed to PKCS8 encode RSA private key")
	pkcs8RSAPem := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Encoded})

	pkcs1Encoded := x509.MarshalPKCS1PrivateKey(rsaKey)
	if pkcs1Encoded == nil {
		t.Fatalf("Failed to PKCS1 encode RSA private key: %s", err)
	}
	pkcs1RSAPem := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs1Encoded})

	for _, test := range []struct { //nolint: tparallel,paralleltest
		name   string
		data   []byte
		errMsg string
	}{
		{
			name:   "not pem encoded",
			data:   []byte("wrong_encoding"),
			errMsg: fmt.Sprintf("%s: bytes are not PEM encoded", badPEMFile),
		},
		{
			name:   "not EC or ML-DSA key",
			data:   pkcs8RSAPem,
			errMsg: fmt.Sprintf("%s: pem bytes do not contain an EC or ML-DSA private key", badPEMFile),
		},
		{
			name:   "not PKCS8 encoded",
			data:   pkcs1RSAPem,
			errMsg: fmt.Sprintf("%s: pem bytes are not PKCS8 encoded", badPEMFile),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := os.WriteFile(
				badPEMFile,
				test.data,
				0o755,
			)
			require.NoError(t, err, "failed to write to wrong encoding file")
			_, err = csp.LoadPrivateKey(badPEMFile)
			require.Error(t, err)
			require.Contains(t, err.Error(), test.errMsg)
			_ = os.Remove(badPEMFile)
		})
	}
}

func TestGeneratePrivateKey(t *testing.T) {
	t.Parallel()
	testDir := t.TempDir()

	expectedFile := filepath.Join(testDir, "priv_sk")
	priv, err := csp.GeneratePrivateKey(testDir, csp.ECDSA)
	require.NoError(t, err, "Failed to generate private key")
	require.NotNil(t, priv, "Should have returned a crypto.Signer")
	require.True(t, checkForFile(expectedFile),
		"Expected to find private key file")

	_, err = csp.GeneratePrivateKey("notExist", csp.ECDSA)
	require.Contains(t, err.Error(), "no such file or directory")
}

func TestECDSASigner(t *testing.T) {
	t.Parallel()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err, "Failed to generate private key")

	signer := csp.ECDSASigner{
		PrivateKey: priv,
	}
	require.Equal(t, priv.Public(), signer.Public().(*ecdsa.PublicKey))
	digest := []byte{1}
	sig, err := signer.Sign(rand.Reader, digest, nil)
	require.NoError(t, err, "Failed to create signature")

	// unmarshal signature
	ecdsaSig := &csp.ECDSASignature{}
	_, err = asn1.Unmarshal(sig, ecdsaSig)
	require.NoError(t, err, "Failed to unmarshal signature")
	// s should not be greater than half order of curve
	halfOrder := new(big.Int).Div(priv.PublicKey.Curve.Params().N, big.NewInt(2))

	if ecdsaSig.S.Cmp(halfOrder) == 1 {
		t.Error("Expected signature with Low S")
	}

	// ensure signature is valid by using standard verify function
	ok := ecdsa.Verify(&priv.PublicKey, digest, ecdsaSig.R, ecdsaSig.S)
	require.True(t, ok, "Expected valid signature")
}

func checkForFile(file string) bool {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return false
	}
	return true
}
