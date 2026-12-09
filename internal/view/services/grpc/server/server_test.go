/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configtest"
)

func TestNew(t *testing.T) {
	t.Parallel()

	t.Run("enabled without address returns error", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    enabled: true
`)
		srv, err := New(p)
		require.EqualError(t, err, "fsc.grpc.enabled is true but fsc.grpc.address is not set")
		require.Nil(t, srv)
	})

	t.Run("enabled with malformed address returns error", func(t *testing.T) {
		t.Parallel()
		for _, addr := range []string{"127.0.0.1", "20000"} {
			p := configtest.ProviderFrom(t, "fsc:\n  grpc:\n    enabled: true\n    address: "+addr+"\n")
			srv, err := New(p)
			require.ErrorContains(t, err, "invalid fsc.grpc.address ["+addr+"]")
			require.Nil(t, srv)
		}
	})

	t.Run("invalid tls config returns error", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - non-existent.crt
`)
		_, err := New(p)
		require.ErrorContains(t, err, "failed resolving fsc.grpc.tls")
	})

	t.Run("enabled with valid config succeeds", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    enabled: true
    address: 127.0.0.1:0
`)
		srv, err := New(p)
		require.NoError(t, err)
		require.NotNil(t, srv)
		defer func() { _ = srv.Stop(context.Background()) }()
	})
}

func TestNewServerConfig_KeepAlive(t *testing.T) {
	t.Parallel()

	t.Run("valid keepalive config", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    connectionTimeout: 10s
    keepalive:
      time: 1m
      timeout: 20s
      max-connection-idle: 30s
`)
		cfg, err := NewServerConfig(p)
		require.NoError(t, err)
		require.Equal(t, 10*time.Second, cfg.ConnectionTimeout)
		require.NotNil(t, cfg.KeepAliveConfig)
		require.Equal(t, time.Minute, cfg.KeepAliveConfig.Time)
		require.Equal(t, 20*time.Second, cfg.KeepAliveConfig.Timeout)
		require.Equal(t, 30*time.Second, cfg.KeepAliveConfig.MaxConnectionIdle)
	})

	t.Run("invalid keepalive config unmarshal error", func(t *testing.T) {
		t.Parallel()
		p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    keepalive: "invalid-string-should-be-map"
`)
		_, err := NewServerConfig(p)
		require.ErrorContains(t, err, "error unmarshalling keep alive config")
	})
}

// fsc.grpc.tls inherits enabled, cert and key from fsc.tls and overrides only the mTLS
// fields — the shape the NWO template emits.
func TestNewServerConfigInheritsFromFscTLS(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  tls:
    enabled: true
    cert:
      file: server.crt
    key:
      file: server.key
    clientAuthRequired: false
  grpc:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientAuthRequired: true
      clientRootCAs:
        files:
          - ca.crt
`)

	got, err := NewServerConfig(p)
	require.NoError(t, err)
	require.True(t, got.SecOpts.UseTLS, "enabled inherited from fsc.tls")
	require.NotEmpty(t, got.SecOpts.Certificate)
	require.NotEmpty(t, got.SecOpts.Key)
	require.True(t, got.SecOpts.RequireClientCert)
	require.Len(t, got.SecOpts.ClientRootCAs, 1)
}

// A misspelled key under a tls: block must fail startup, naming the key.
func TestNewServerConfigRejectsMisspelledKey(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  grpc:
    enabled: true
    address: 127.0.0.1:0
    tls:
      enabled: true
      clientAuthRequird: true
`)

	_, err := NewServerConfig(p)
	require.ErrorContains(t, err, "clientauthrequird")
}
