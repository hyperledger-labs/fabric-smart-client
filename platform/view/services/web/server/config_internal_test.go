/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"crypto/tls"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configtest"
)

func TestNewFromConfig(t *testing.T) {
	t.Parallel()

	t.Run("enabled without address fails", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  web:
    enabled: true
`)
		_, err := NewFromConfig(p)
		require.ErrorContains(t, err, "fsc.web.address is not set")
	})

	t.Run("invalid tls fails", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  web:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - non-existent.crt
`)
		_, err := NewFromConfig(p)
		require.ErrorContains(t, err, "failed resolving fsc.web.tls")
	})

	t.Run("enabled succeeds", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  web:
    enabled: true
    address: 127.0.0.1:0
`)
		ws, err := NewFromConfig(p)
		require.NoError(t, err)
		require.NotNil(t, ws)
	})
}

// The web listener resolves through the same parent, and keeps its three-way client auth.
func TestNewFromConfigTLSOptionalClientAuth(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  tls:
    enabled: true
    cert:
      file: server.crt
    key:
      file: server.key
  web:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - ca.crt
`)

	s, err := NewFromConfig(p)
	require.NoError(t, err)
	got := s.options.TLS
	require.True(t, got.UseTLS)
	require.False(t, got.RequireClientCert)

	cfg, err := got.TLSConfig()
	require.NoError(t, err)
	require.Equal(t, tls.VerifyClientCertIfGiven, cfg.ClientAuth,
		"client root CAs without clientAuthRequired must still verify a cert if offered")
}
