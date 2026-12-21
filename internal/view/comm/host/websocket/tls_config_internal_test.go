/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type extraCAs [][]byte

func (e extraCAs) ExtraCAs() [][]byte { return e }

// Both builders apply the same rules to their keypair, and trust only the configured pool.
func TestTLSConfigBuildersRejectBadMaterial(t *testing.T) {
	t.Parallel()
	cert, key, err := GenerateTestCert("node")
	require.NoError(t, err)

	// NewHost relies on (nil, nil) to refuse a host without TLS.
	cfg, err := newClientTLSConfig(nil, grpcconn.SecureOptions{}, nil)
	require.NoError(t, err)
	require.Nil(t, cfg)
	cfg, err = newServerTLSConfig(nil, grpcconn.SecureOptions{}, nil, nil)
	require.NoError(t, err)
	require.Nil(t, cfg)

	for name, build := range map[string]func(*x509.CertPool, grpcconn.SecureOptions) (*tls.Config, error){
		"client": func(pool *x509.CertPool, opts grpcconn.SecureOptions) (*tls.Config, error) {
			return newClientTLSConfig(pool, opts, nil)
		},
		"server": func(pool *x509.CertPool, opts grpcconn.SecureOptions) (*tls.Config, error) {
			return newServerTLSConfig(pool, opts, nil, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := build(x509.NewCertPool(), grpcconn.SecureOptions{Certificate: cert})
			require.ErrorContains(t, err, "both "+name+" key and cert must be set")

			_, err = build(x509.NewCertPool(), grpcconn.SecureOptions{Certificate: []byte("junk"), Key: []byte("junk")})
			require.ErrorContains(t, err, "failed to load "+name+" x509 certificates")

			base := x509.NewCertPool()
			cfg, err := build(base, grpcconn.SecureOptions{Certificate: cert, Key: key, RequireClientCert: true})
			require.NoError(t, err)
			if name == "server" {
				require.Same(t, base, cfg.ClientCAs)
			} else {
				require.Same(t, base, cfg.RootCAs)
			}
		})
	}
}

// With an identity key and no key bytes, as for a key in an HSM, both directions sign their
// handshake with that key: a mutual TLS handshake between them succeeds.
func TestTLSConfigBuildersSignWithIdentityKey(t *testing.T) {
	t.Parallel()
	certPEM, keyPEM, err := GenerateTestCert("node")
	require.NoError(t, err)
	block, _ := pem.Decode(keyPEM)
	require.NotNil(t, block)
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	require.NoError(t, err)
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(certPEM))

	opts := grpcconn.SecureOptions{Certificate: certPEM, RequireClientCert: true}
	serverCfg, err := newServerTLSConfig(pool, opts, key.(crypto.Signer), nil)
	require.NoError(t, err)
	clientCfg, err := newClientTLSConfig(pool, opts, key.(crypto.Signer))
	require.NoError(t, err)
	clientCfg.ServerName = "localhost"

	c, s := net.Pipe()
	defer func() { _ = c.Close() }()
	defer func() { _ = s.Close() }()
	serverErr := make(chan error, 1)
	go func() { serverErr <- tls.Server(s, serverCfg).HandshakeContext(t.Context()) }()
	require.NoError(t, tls.Client(c, clientCfg).HandshakeContext(t.Context()))
	require.NoError(t, <-serverErr)
}

func TestWithExtraCAs(t *testing.T) {
	t.Parallel()
	otherCA, _, err := GenerateTestCert("other")
	require.NoError(t, err)
	base := x509.NewCertPool()

	// Without extra CAs the configured pool is used as is.
	require.Same(t, base, withExtraCAs(base, nil))

	// A valid extra CA lands in a clone; the configured pool is never mutated.
	withOther := withExtraCAs(base, [][]byte{otherCA})
	require.False(t, base.Equal(withOther))
	require.True(t, base.Equal(x509.NewCertPool()))

	// An extra CA that is not a PEM certificate is skipped, not fatal, and does not keep the
	// valid ones out.
	require.True(t, withOther.Equal(withExtraCAs(base, [][]byte{[]byte("not a pem"), otherCA})))
}

func TestClientTLSConfigPresentsConfiguredCertificate(t *testing.T) {
	t.Parallel()
	certPEM, key, err := GenerateTestCert("node")
	require.NoError(t, err)
	cfg, err := newClientTLSConfig(x509.NewCertPool(), grpcconn.SecureOptions{Certificate: certPEM, Key: key}, nil)
	require.NoError(t, err)
	require.Equal(t, uint16(tls.VersionTLS13), cfg.MinVersion)
	require.Equal(t, uint16(tls.VersionTLS13), cfg.MaxVersion)

	dn, err := asn1.Marshal(pkix.Name{CommonName: "some-ca"}.ToRDNSequence())
	require.NoError(t, err)
	want, err := tls.X509KeyPair(certPEM, key)
	require.NoError(t, err)

	// A DN that cannot be parsed is only logged; the certificate is still returned.
	got, err := cfg.GetClientCertificate(&tls.CertificateRequestInfo{AcceptableCAs: [][]byte{dn, []byte("garbage")}})
	require.NoError(t, err)
	require.Equal(t, want.Certificate, got.Certificate)
}

func TestServerTLSConfigClientAuth(t *testing.T) {
	t.Parallel()
	cert, key, err := GenerateTestCert("node")
	require.NoError(t, err)
	otherCA, _, err := GenerateTestCert("other")
	require.NoError(t, err)
	opts := func(required bool) grpcconn.SecureOptions {
		return grpcconn.SecureOptions{Certificate: cert, Key: key, RequireClientCert: required}
	}

	t.Run("not required", func(t *testing.T) {
		t.Parallel()
		cfg, err := newServerTLSConfig(x509.NewCertPool(), opts(false), nil, extraCAs{})
		require.NoError(t, err)
		require.Equal(t, tls.NoClientCert, cfg.ClientAuth)
		require.Nil(t, cfg.GetConfigForClient)
	})

	t.Run("required", func(t *testing.T) {
		t.Parallel()
		base := x509.NewCertPool()
		provider := extraCAs{}
		cfg, err := newServerTLSConfig(base, opts(true), nil, &provider)
		require.NoError(t, err)
		require.Equal(t, tls.RequireAndVerifyClientCert, cfg.ClientAuth)

		// The extra CAs are re-read on every handshake.
		perHandshake, err := cfg.GetConfigForClient(&tls.ClientHelloInfo{})
		require.NoError(t, err)
		require.Same(t, cfg, perHandshake)

		provider = extraCAs{otherCA}
		perHandshake, err = cfg.GetConfigForClient(&tls.ClientHelloInfo{})
		require.NoError(t, err)
		require.NotSame(t, cfg, perHandshake)
		require.False(t, base.Equal(perHandshake.ClientCAs))
		require.True(t, base.Equal(x509.NewCertPool()), "the configured pool must not be mutated")

		// A resolver ID that is not a certificate does not fail the handshake or drop the
		// valid extra CAs.
		withOther := perHandshake.ClientCAs
		provider = extraCAs{[]byte("not a pem"), otherCA}
		perHandshake, err = cfg.GetConfigForClient(&tls.ClientHelloInfo{})
		require.NoError(t, err)
		require.True(t, withOther.Equal(perHandshake.ClientCAs))
	})

	t.Run("anchor known at startup is withdrawn", func(t *testing.T) {
		t.Parallel()
		base := x509.NewCertPool()
		provider := extraCAs{otherCA}
		cfg, err := newServerTLSConfig(base, opts(true), nil, &provider)
		require.NoError(t, err)

		provider = extraCAs{}
		perHandshake, err := cfg.GetConfigForClient(&tls.ClientHelloInfo{})
		require.NoError(t, err)
		require.Same(t, base, perHandshake.ClientCAs)
	})
}

func TestNewConfigParsesWebsocketOptions(t *testing.T) {
	t.Parallel()
	withOpts := func(listenAddress, opts string) string {
		return strings.Replace(
			strings.Replace(p2pCore, "/ip4/127.0.0.1/tcp/9000", listenAddress, 1),
			"      websocket:\n", "      websocket:\n"+opts, 1)
	}
	load := func(t *testing.T, body string) (*config, error) {
		t.Helper()
		dir, _, _ := writeNodeDir(t, body)
		cs, err := vconfig.NewService(dir)
		require.NoError(t, err)
		return NewConfig(cs, nil)
	}

	t.Run("defaults", func(t *testing.T) {
		t.Parallel()
		cfg, err := load(t, p2pCore)
		require.NoError(t, err)
		require.Equal(t, 100, cfg.MaxSubConns())
		require.Empty(t, cfg.CORSAllowedOrigins())
	})

	t.Run("overrides", func(t *testing.T) {
		t.Parallel()
		cfg, err := load(t, withOpts("/ip4/127.0.0.1/tcp/9000",
			"        maxSubConns: 7\n        corsAllowedOrigins: \" a, ,b \"\n"))
		require.NoError(t, err)
		require.Equal(t, 7, cfg.MaxSubConns())
		require.Equal(t, []string{"a", "b"}, cfg.CORSAllowedOrigins())
	})

	t.Run("empty cors", func(t *testing.T) {
		t.Parallel()
		cfg, err := load(t, withOpts("/ip4/127.0.0.1/tcp/9000", "        corsAllowedOrigins: \"\"\n"))
		require.NoError(t, err)
		require.Empty(t, cfg.CORSAllowedOrigins())
	})

	t.Run("invalid listen address", func(t *testing.T) {
		t.Parallel()
		_, err := load(t, withOpts("not-a-multiaddr", ""))
		require.ErrorContains(t, err, "failed parsing fsc.p2p.listenAddress [not-a-multiaddr]")
	})
}

func TestPublicKeyID(t *testing.T) {
	t.Parallel()
	raw := []byte("raw key")
	id, err := PKIDSynthesizer{}.PublicKeyID(raw)
	require.NoError(t, err)
	want := sha256.Sum256(raw)
	require.Equal(t, want[:], id)

	// A key type other than []byte, *ecdsa.PublicKey or *mldsa.PublicKey,
	// such as Ed25519, is rejected: signature.NewVerifier does not support
	// it either, so it must fail here rather than succeed and break later
	// on the first signature.
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	_, err = PKIDSynthesizer{}.PublicKeyID(pub)
	require.ErrorContains(t, err, "unsupported key type [ed25519.PublicKey]")
}
