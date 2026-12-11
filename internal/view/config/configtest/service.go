/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package configtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// ServiceFrom writes body as core.yaml into a temporary directory and loads it, so a test
// exercises the real resolution path: lowercased keys, TranslatePath, file reads. The
// directory also holds a server certificate and key for 127.0.0.1 (server.crt, server.key)
// and the CA that issued them (ca.crt), which body can refer to by file name.
func ServiceFrom(t *testing.T, body string) *config.Service {
	t.Helper()
	cs, _ := ServiceWithCA(t, body)
	return cs
}

// ServiceWithCA is ServiceFrom that also returns the CA, so a test can mint client
// certificates that a listener with clientRootCAs ca.crt verifies.
func ServiceWithCA(t *testing.T, body string) (*config.Service, tlsgen.CA) {
	t.Helper()
	dir := t.TempDir()

	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	kp, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.crt"), kp.Cert, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.key"), kp.Key, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), ca.CertBytes(), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yaml"), []byte(body), 0o600))

	cs, err := config.NewService(dir)
	require.NoError(t, err)
	return cs, ca
}
