/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package pkcs11

import (
	"crypto/ecdsa"
	"os"
	"path/filepath"
	"testing"

	"github.com/hyperledger/fabric-lib-go/bccsp/utils"
	"github.com/stretchr/testify/require"

	ix509 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

type fakeConfig map[string]string

func (f fakeConfig) GetPath(key string) string      { return f[key] }
func (f fakeConfig) GetString(key string) string    { return f[key] }
func (fakeConfig) GetStringSlice(string) []string   { return nil }
func (fakeConfig) TranslatePath(path string) string { return path }

func driverWith(cfg fakeConfig) *Driver { return &Driver{config: cfg} }

func writeCert(t *testing.T, alg string) (cfg fakeConfig, certPEM, keyPEM []byte) {
	t.Helper()
	certPEM, keyPEM = sigtest.NewKeyPair(t, alg)
	certFile := filepath.Join(t.TempDir(), "cert.pem")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	return fakeConfig{"fsc.identity.cert.file": certFile}, certPEM, keyPEM
}

func TestLoadRejectsKeyFile(t *testing.T) {
	t.Parallel()

	cfg, _, _ := writeCert(t, sigtest.ECDSA)
	cfg["fsc.identity.key.file"] = "key.pem"

	_, err := driverWith(cfg).Load(t.Context(), cfg)
	require.ErrorContains(t, err, "fsc.identity.key.file [key.pem] must not be set")
}

func TestLoadRejectsMLDSA(t *testing.T) {
	t.Parallel()

	cfg, _, _ := writeCert(t, sigtest.MLDSA65)

	_, err := driverWith(cfg).Load(t.Context(), cfg)
	require.ErrorContains(t, err, "supports ECDSA only")
}

// TestViewSignerVerifies checks that a signature viewSigner makes with a crypto.Signer is
// low-S and what the verifier of the certificate accepts, as for a key the file driver loads.
// A raw ECDSA signature is low-S half of the time, so one signature would not catch a signer
// that stopped normalizing.
func TestViewSignerVerifies(t *testing.T) {
	t.Parallel()

	_, certPEM, keyPEM := writeCert(t, sigtest.ECDSA)
	cert, err := ix509.PemDecodeCert(certPEM)
	require.NoError(t, err)
	key, err := ix509.PemDecodeKey(keyPEM)
	require.NoError(t, err)
	verifier, err := sig.NewVerifier(cert.PublicKey)
	require.NoError(t, err)

	msg := []byte("pkcs11 view signer")
	ecdsaKey, ok := key.(*ecdsa.PrivateKey)
	require.True(t, ok)
	signer := &viewSigner{key: ecdsaKey, pub: &ecdsaKey.PublicKey}
	for range 32 {
		signature, err := signer.Sign(msg)
		require.NoError(t, err)
		_, sValue, err := utils.UnmarshalECDSASignature(signature)
		require.NoError(t, err)
		lowS, err := utils.IsLowS(&ecdsaKey.PublicKey, sValue)
		require.NoError(t, err)
		require.True(t, lowS, "viewSigner signs low-S")
		require.NoError(t, verifier.Verify(msg, signature))
	}
}
