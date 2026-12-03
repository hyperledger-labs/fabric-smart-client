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

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

// fakeConfigProvider implements driver.ConfigProvider for the test. Only
// GetPath is exercised by Driver.Load; the other two methods are never
// called.
type fakeConfigProvider struct {
	paths map[string]string
}

func (f *fakeConfigProvider) GetPath(key string) string {
	return f.paths[key]
}

func (*fakeConfigProvider) GetStringSlice(string) []string {
	return nil
}

func (*fakeConfigProvider) TranslatePath(path string) string {
	return path
}

func writeKeyPair(t *testing.T, certPEM, keyPEM []byte) *fakeConfigProvider {
	t.Helper()

	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))

	return &fakeConfigProvider{paths: map[string]string{
		"fsc.identity.cert.file": certFile,
		"fsc.identity.key.file":  keyFile,
	}}
}

func TestLoadMLDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
	cp := writeKeyPair(t, certPEM, keyPEM)

	driver := &Driver{}
	id, signer, verifier, err := driver.Load(cp)
	require.NoError(t, err)
	require.Equal(t, certPEM, []byte(id))

	msg := []byte("mldsa driver load")
	sig, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sig))
}

func TestLoadECDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.ECDSA)
	cp := writeKeyPair(t, certPEM, keyPEM)

	driver := &Driver{}
	id, signer, verifier, err := driver.Load(cp)
	require.NoError(t, err)
	require.Equal(t, certPEM, []byte(id))

	msg := []byte("ecdsa driver load")
	sig, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sig))
}

func TestLoadMismatchedKey(t *testing.T) {
	t.Parallel()

	certPEM, _ := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
	_, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
	cp := writeKeyPair(t, certPEM, keyPEM)

	driver := &Driver{}
	_, _, _, err := driver.Load(cp)
	require.ErrorContains(t, err, "does not match")
}

func TestLoadMismatchedKeyType(t *testing.T) {
	t.Parallel()

	certPEM, _ := signaturetest.NewKeyPair(t, signaturetest.ECDSA)
	_, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
	cp := writeKeyPair(t, certPEM, keyPEM)

	driver := &Driver{}
	_, _, _, err := driver.Load(cp)
	require.ErrorContains(t, err, "does not match")
}

func TestLoadPublicKeyAsCertFails(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.ECDSA)
	block, _ := pem.Decode(certPEM)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	pubDER, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	require.NoError(t, err)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	cp := writeKeyPair(t, pubPEM, keyPEM)

	driver := &Driver{}
	_, _, _, err = driver.Load(cp)
	require.Error(t, err)
}
