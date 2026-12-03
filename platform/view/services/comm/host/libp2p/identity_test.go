/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature/signaturetest"
)

// TestNewCryptoPrivKeyRejectsMLDSA checks that an fsc.identity.key.file
// holding an ML-DSA key fails with an error pointing at the websocket host,
// since libp2p's security handshake only supports ECDSA.
func TestNewCryptoPrivKeyRejectsMLDSA(t *testing.T) {
	t.Parallel()

	_, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)
	keyPath := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600))

	_, err := newCryptoPrivKeyFromMSP(keyPath)
	require.Error(t, err)
	require.Contains(t, err.Error(), "websocket")
}

// TestNewCryptoPrivKeyFromMSPNonPEMNamesPath checks that a decode failure on
// an fsc.identity.key.file names the file path and never the key bytes, so a
// stray byte or CRLF line endings in the file don't end up in the node log.
func TestNewCryptoPrivKeyFromMSPNonPEMNamesPath(t *testing.T) {
	t.Parallel()

	keyPath := filepath.Join(t.TempDir(), "key.pem")
	contents := []byte("not a pem file, just some random bytes\r\n")
	require.NoError(t, os.WriteFile(keyPath, contents, 0o600))

	_, err := newCryptoPrivKeyFromMSP(keyPath)
	require.Error(t, err)
	require.Contains(t, err.Error(), keyPath)
	require.NotContains(t, err.Error(), string(contents))
}
