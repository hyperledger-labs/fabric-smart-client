/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package file

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sig/sigtest"
)

// fakeConfig implements driver.Config for the test. Only GetPath is
// exercised by Driver.Load; the other two methods are never called.
type fakeConfig struct {
	paths map[string]string
}

func (f *fakeConfig) GetPath(key string) string {
	return f.paths[key]
}

func (*fakeConfig) GetStringSlice(string) []string {
	return nil
}

func (*fakeConfig) TranslatePath(path string) string {
	return path
}

func writeKeyPair(t *testing.T, certPEM, keyPEM []byte) *fakeConfig {
	t.Helper()

	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))

	return &fakeConfig{paths: map[string]string{
		"fsc.identity.cert.file": certFile,
		"fsc.identity.key.file":  keyFile,
	}}
}

// TestLoadMSPFolder loads the default identity of the identity service's test MSP folder.
func TestLoadMSPFolder(t *testing.T) {
	t.Parallel()

	msp := filepath.Join("..", "..", "..", "..", "..", "platform", "view", "services", "id", "testdata", "default")
	cfg := &fakeConfig{paths: map[string]string{
		"fsc.identity.cert.file": filepath.Join(msp, "signcerts", "default.pem"),
		"fsc.identity.key.file":  filepath.Join(msp, "keystore", "priv_sk"),
	}}

	ident, err := (&Driver{}).Load(t.Context(), cfg)
	require.NoError(t, err)
	certPEM, err := os.ReadFile(filepath.Join(msp, "signcerts", "default.pem"))
	require.NoError(t, err)
	require.Equal(t, certPEM, []byte(ident.ID))

	msg := []byte("msp folder driver load")
	sig, err := ident.Signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, ident.Verifier.Verify(msg, sig))
}

func TestLoadMLDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)
	cfg := writeKeyPair(t, certPEM, keyPEM)

	ident, err := (&Driver{}).Load(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, certPEM, []byte(ident.ID))

	msg := []byte("mldsa driver load")
	sig, err := ident.Signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, ident.Verifier.Verify(msg, sig))
}

func TestLoadECDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.ECDSA)
	cfg := writeKeyPair(t, certPEM, keyPEM)

	ident, err := (&Driver{}).Load(t.Context(), cfg)
	require.NoError(t, err)
	require.Equal(t, certPEM, []byte(ident.ID))

	msg := []byte("ecdsa driver load")
	sig, err := ident.Signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, ident.Verifier.Verify(msg, sig))
}

func TestLoadMismatchedKey(t *testing.T) {
	t.Parallel()

	certPEM, _ := sigtest.NewKeyPair(t, sigtest.MLDSA65)
	_, keyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)
	cfg := writeKeyPair(t, certPEM, keyPEM)

	_, err := (&Driver{}).Load(t.Context(), cfg)
	require.ErrorContains(t, err, "does not match")
}

func TestLoadMismatchedKeyType(t *testing.T) {
	t.Parallel()

	certPEM, _ := sigtest.NewKeyPair(t, sigtest.ECDSA)
	_, keyPEM := sigtest.NewKeyPair(t, sigtest.MLDSA65)
	cfg := writeKeyPair(t, certPEM, keyPEM)

	_, err := (&Driver{}).Load(t.Context(), cfg)
	require.ErrorContains(t, err, "does not match")
}

func TestLoadPublicKeyAsCertFails(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := sigtest.NewKeyPair(t, sigtest.ECDSA)
	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	pubDER, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	cfg := writeKeyPair(t, pubPEM, keyPEM)

	_, err = (&Driver{}).Load(t.Context(), cfg)
	require.Error(t, err)
}
