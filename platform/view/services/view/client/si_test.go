/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

func TestNewX509SigningIdentityMLDSA(t *testing.T) {
	t.Parallel()

	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)

	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))

	id, err := NewX509SigningIdentity(certPath, keyPath)
	require.NoError(t, err)

	serialized, err := id.Serialize()
	require.NoError(t, err)
	require.Equal(t, certPEM, serialized)

	msg := []byte("mldsa signing identity")
	sig, err := id.Sign(msg)
	require.NoError(t, err)

	block, _ := pem.Decode(keyPEM)
	require.NotNil(t, block)
	rawKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	require.NoError(t, err)
	sk, ok := rawKey.(*mldsa.PrivateKey)
	require.True(t, ok)

	require.NoError(t, mldsa.Verify(sk.PublicKey(), msg, sig, nil))
}
