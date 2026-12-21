/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// writeNodeDir lays out a node directory with an application identity certificate and a
// SEPARATE transport keypair, so a test can tell the two apart.
func writeNodeDir(t *testing.T, body string) (dir string, identityCert, transportCert []byte) {
	t.Helper()
	dir = t.TempDir()

	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	identity, err := ca.NewClientCertKeyPair()
	require.NoError(t, err)
	transport, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)
	require.NotEqual(t, identity.Cert, transport.Cert)

	for name, content := range map[string][]byte{
		"identity.crt": identity.Cert,
		"identity.key": identity.Key,
		"p2p.crt":      transport.Cert,
		"p2p.key":      transport.Key,
		"ca.crt":       ca.CertBytes(),
		"core.yaml":    []byte(body),
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), content, 0o600))
	}
	return dir, identity.Cert, transport.Cert
}

const p2pCore = `
fsc:
  identity:
    cert:
      file: identity.crt
    key:
      file: identity.key
  p2p:
    listenAddress: /ip4/127.0.0.1/tcp/9000
    opts:
      websocket:
        tls:
          enabled: true
          rootCAs:
            files:
              - ca.crt
          clientRootCAs:
            files:
              - ca.crt
`

// The transport keypair IS the identity keypair, and must stay that way: the peer ID a host
// announces is derived from the public key of its verified TLS certificate
// (ws.expectedPeerIDFromRequest), and the receiver rejects a mismatch. Giving P2P a separate
// certificate silently breaks every session with "peer identity binding failed".
func TestTransportKeypairIsTheIdentityKeypair(t *testing.T) {
	t.Parallel()
	dir, identityCert, transportCert := writeNodeDir(t, p2pCore)

	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)
	cfg, err := NewConfig(cs, nil)
	require.NoError(t, err)

	require.Equal(t, filepath.Join(dir, "identity.crt"), cfg.CertPath(),
		"CertPath feeds nodeID via ExtractPKI and must stay on fsc.identity")
	require.Equal(t, identityCert, cfg.serverTLS.Certificate,
		"the listener must present the identity certificate, or the peer ID binding fails")
	require.Equal(t, identityCert, cfg.clientTLS.Certificate)
	require.NotEqual(t, transportCert, cfg.serverTLS.Certificate)
}

// An explicit transport keypair other than the identity one is rejected rather than
// presented, which would break the same binding.
func TestNewConfigRejectsANonIdentityTransportKeypair(t *testing.T) {
	t.Parallel()
	dir, _, _ := writeNodeDir(t, p2pCore+"          cert:\n            file: p2p.crt\n"+
		"          key:\n            file: p2p.key\n")
	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)

	_, err = NewConfig(cs, nil)
	require.ErrorContains(t, err, "cert must be the fsc.identity certificate")
}

// fsc.tls holds the LISTENER certificate, which is a different credential. The P2P block
// must not inherit it, or the binding above breaks.
func TestP2PDoesNotInheritTheListenerKeypair(t *testing.T) {
	t.Parallel()
	body := `
fsc:
  identity:
    cert:
      file: identity.crt
    key:
      file: identity.key
  tls:
    enabled: true
    cert:
      file: p2p.crt
    key:
      file: p2p.key
  p2p:
    listenAddress: /ip4/127.0.0.1/tcp/9000
    opts:
      websocket:
        tls:
          enabled: true
`
	dir, identityCert, listenerCert := writeNodeDir(t, body)
	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)

	cfg, err := NewConfig(cs, nil)
	require.NoError(t, err)
	require.Equal(t, identityCert, cfg.serverTLS.Certificate)
	require.NotEqual(t, listenerCert, cfg.serverTLS.Certificate,
		"fsc.tls must not supply the P2P transport keypair")
}

// Websocket P2P has always required mutual TLS.
func TestNewConfigDefaultsToMutualTLS(t *testing.T) {
	t.Parallel()
	dir, _, _ := writeNodeDir(t, p2pCore)

	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)
	cfg, err := NewConfig(cs, nil)
	require.NoError(t, err)
	require.True(t, cfg.serverTLS.RequireClientCert)
}

// An invalid root CA is caught when the pool is built, not silently ignored or panicked.
func TestClientAndServerTLSConfigRejectInvalidRootCA(t *testing.T) {
	t.Parallel()
	dir, _, _ := writeNodeDir(t, p2pCore)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), []byte("not a pem"), 0o600))

	cs, err := vconfig.NewService(dir)
	require.NoError(t, err)
	cfg, err := NewConfig(cs, nil)
	require.NoError(t, err)

	_, err = cfg.ClientTLSConfig()
	require.ErrorContains(t, err, "failed to build client root CA pool")

	_, err = cfg.ServerTLSConfig(nil)
	require.ErrorContains(t, err, "failed to build server root CA pool")
}

// A key that no longer exists, and a key that never did, are both rejected rather than
// silently discarded. The two cases differ only in the tls: block.
func TestNewConfigRejectsBadP2PTLSKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, tlsBlock, wantErr string }{{
		// serverRootCAs was renamed to rootCAs.
		name: "a removed key",
		tlsBlock: "          enabled: true\n" +
			"          serverRootCAs:\n            files:\n              - ca.crt\n",
		wantErr: "serverrootcas",
	}, {
		name:     "a misspelled key",
		tlsBlock: "          clientAuthRequird: true\n",
		wantErr:  "clientauthrequird",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, _, _ := writeNodeDir(t, `
fsc:
  identity:
    cert:
      file: identity.crt
    key:
      file: identity.key
  p2p:
    listenAddress: /ip4/127.0.0.1/tcp/9000
    opts:
      websocket:
        tls:
`+tc.tlsBlock)
			cs, err := vconfig.NewService(dir)
			require.NoError(t, err)

			_, err = NewConfig(cs, nil)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestKeepalive(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		yaml     string
		interval time.Duration
		timeout  time.Duration
	}{
		{name: "unset keeps the default on", interval: DefaultKeepaliveInterval, timeout: DefaultKeepaliveTimeout},
		{name: "configured", yaml: "        keepalive:\n          interval: 1m\n          timeout: 5s\n", interval: time.Minute, timeout: 5 * time.Second},
		{name: "zero interval turns it off", yaml: "        keepalive:\n          interval: 0s\n", interval: 0, timeout: DefaultKeepaliveTimeout},
		{name: "minimum interval", yaml: "        keepalive:\n          interval: 1s\n", interval: time.Second, timeout: DefaultKeepaliveTimeout},
		{name: "zero timeout falls back to the default", yaml: "        keepalive:\n          interval: 1m\n          timeout: 0s\n", interval: time.Minute, timeout: DefaultKeepaliveTimeout},
		{name: "minimum timeout", yaml: "        keepalive:\n          timeout: 1s\n", interval: DefaultKeepaliveInterval, timeout: time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, _, _ := writeNodeDir(t, p2pCore+tt.yaml)
			cs, err := vconfig.NewService(dir)
			require.NoError(t, err)
			cfg, err := NewConfig(cs, nil)
			require.NoError(t, err)
			require.Equal(t, tt.interval, cfg.KeepaliveInterval())
			require.Equal(t, tt.timeout, cfg.KeepaliveTimeout())
		})
	}

	// A value without a unit parses as nanoseconds, so 30 meant as 30s would ping in a busy
	// loop; an interval that is neither 0 nor at least a second fails the configuration.
	for _, v := range []string{"30", "500ms", "-1s"} {
		t.Run("rejects interval "+v, func(t *testing.T) {
			t.Parallel()
			dir, _, _ := writeNodeDir(t, p2pCore+"        keepalive:\n          interval: "+v+"\n")
			cs, err := vconfig.NewService(dir)
			require.NoError(t, err)
			_, err = NewConfig(cs, nil)
			require.ErrorContains(t, err, "fsc.p2p.opts.websocket.keepalive.interval")
			require.ErrorContains(t, err, "must be 0 or at least 1s")
		})
	}

	// The same applies to the timeout: 10 meant as 10s would close every websocket at once.
	for _, v := range []string{"10", "500ms", "-1s"} {
		t.Run("rejects timeout "+v, func(t *testing.T) {
			t.Parallel()
			dir, _, _ := writeNodeDir(t, p2pCore+"        keepalive:\n          timeout: "+v+"\n")
			cs, err := vconfig.NewService(dir)
			require.NoError(t, err)
			_, err = NewConfig(cs, nil)
			require.ErrorContains(t, err, "fsc.p2p.opts.websocket.keepalive.timeout")
			require.ErrorContains(t, err, "must be 0 or at least 1s")
		})
	}
}
