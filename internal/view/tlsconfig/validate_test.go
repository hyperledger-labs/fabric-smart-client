/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tlsconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type resolveFn func(ConfigSource) (grpcconn.SecureOptions, error)

func server(key string) resolveFn {
	return func(s ConfigSource) (grpcconn.SecureOptions, error) { return ResolveServer(s, "fsc.tls", key) }
}

func client(key string) resolveFn {
	return func(s ConfigSource) (grpcconn.SecureOptions, error) { return ResolveClient(s, key) }
}

func TestValidate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert, key, ca := writeKeyPair(t, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "junk.crt"), []byte("nope"), 0o600))
	file := func(p string) map[string]any { return map[string]any{"file": p} }
	files := func(p string) map[string]any { return map[string]any{"files": []any{p}} }

	for _, tc := range []struct {
		name    string
		subtree map[string]any
		at      string
		resolve func(string) resolveFn
		wantErr []string
		check   func(*testing.T, grpcconn.SecureOptions)
	}{{
		name:    "enabled without a keypair is an error naming the block",
		at:      "fsc.grpc.tls",
		resolve: server,
		subtree: map[string]any{"enabled": true},
		wantErr: []string{"cert.file or key.file is missing", "fsc.grpc.tls"},
	}, {
		// The #1111 regression, named so it cannot be deleted by accident.
		name:    "clientAuthRequired with an empty pool is an error (regression #1111)",
		at:      "fsc.grpc.tls",
		resolve: server,
		subtree: map[string]any{
			"enabled": true, "cert": file(cert), "key": file(key), "clientauthrequired": true,
		},
		wantErr: []string{"no client certificate could ever verify"},
	}, {
		name:    "exactly one half of the client keypair is an error",
		at:      "fabric.mynet.tls",
		resolve: client,
		subtree: map[string]any{"enabled": true, "rootcas": files(ca), "clientcert": file(cert)},
		wantErr: []string{"set both or neither"},
	}, {
		name:    "clientAuthEnabled without a keypair is an error",
		at:      "fabric.mynet.tls",
		resolve: client,
		subtree: map[string]any{"enabled": true, "rootcas": files(ca), "clientauthenabled": true},
		wantErr: []string{"clientAuthEnabled is true but"},
	}, {
		name:    "a missing file fails at startup, not at first connection",
		at:      "fsc.grpc.tls",
		resolve: server,
		subtree: map[string]any{"enabled": true, "cert": file("nope.crt"), "key": file("nope.key")},
		wantErr: []string{"cannot read", "nope.crt"},
	}, {
		name:    "a non-PEM CA is rejected before any listener binds",
		at:      "fsc.grpc.tls",
		resolve: server,
		subtree: map[string]any{
			"enabled": true, "cert": file(cert), "key": file(key),
			"clientauthrequired": true, "clientrootcas": files("junk.crt"),
		},
		// Resolution loads the bytes; TLSConfig rejects the non-PEM CA. Both run before a
		// listener binds, which is the guarantee that matters.
		check: func(t *testing.T, so grpcconn.SecureOptions) {
			t.Helper()
			_, err := so.TLSConfig()
			require.ErrorContains(t, err, "not a valid PEM block")
		},
	}, {
		// enabled:false with a keypair present warns rather than failing — a mistake worth
		// naming, not a reason to refuse to start.
		name:    "disabled with material present still resolves",
		at:      "fsc.grpc.tls",
		resolve: server,
		subtree: map[string]any{"enabled": false, "cert": file(cert), "key": file(key)},
		check: func(t *testing.T, so grpcconn.SecureOptions) {
			t.Helper()
			require.False(t, so.UseTLS)
		},
	}, {
		// The web listener's supported "verify if offered" state is not an error.
		name:    "client root CAs without clientAuthRequired is fine",
		at:      "fsc.web.tls",
		resolve: server,
		subtree: map[string]any{
			"enabled": true, "cert": file(cert), "key": file(key), "clientrootcas": files(ca),
		},
		check: func(t *testing.T, so grpcconn.SecureOptions) {
			t.Helper()
			require.False(t, so.RequireClientCert)
			require.Len(t, so.ClientRootCAs, 1)
		},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := fakeSource{dir: dir, subtrees: map[string]map[string]any{tc.at: tc.subtree}}
			got, err := tc.resolve(tc.at)(src)
			if len(tc.wantErr) > 0 {
				for _, want := range tc.wantErr {
					require.ErrorContains(t, err, want)
				}
				return
			}
			require.NoError(t, err)
			tc.check(t, got)
		})
	}
}

// Node keys are absolute, so the prefix narrows the search. They are also leaf values, not
// subtrees: detecting only subtrees silently passed the whole migration table once already.
func TestCheckRemovedNodeKeys(t *testing.T) {
	t.Parallel()
	set := fakeSource{dir: t.TempDir(), subtrees: map[string]map[string]any{
		"fsc.metrics.prometheus":  {"tls": true},
		"fsc.web":                 {"viewtimeout": "10s"},
		"fsc.grpc.authentication": {"timewindow": "1m"},
		"fsc.client":              {"certs": []any{"a.pem"}},
	}}

	err := CheckRemovedConfigKeys(set, "fsc")
	require.ErrorContains(t, err, "has been removed")
	require.ErrorContains(t, err, "fsc.metrics.prometheus.tls")
	require.ErrorContains(t, err, "fsc.metrics.clientAuthRequired")
	require.ErrorContains(t, err, "fsc.web.viewtimeout")
	require.ErrorContains(t, err, "fsc.view.remote.timeout")
	require.ErrorContains(t, err, "fsc.view.remote.timeWindow")
	require.ErrorContains(t, err, "fsc.view.remote.clients")

	require.NoError(t, CheckRemovedConfigKeys(set, "fsc.p2p"),
		"a narrower prefix must not reach a key outside it")
	require.NoError(t, CheckRemovedConfigKeys(fakeSource{dir: t.TempDir()}, "fsc"),
		"a configuration without the key must pass")
}

// The node check must not reach a network's keys: a network key is not a node key with a
// prefix.
func TestCheckRemovedKeysScopesAreSeparate(t *testing.T) {
	t.Parallel()
	network := fakeSource{dir: t.TempDir(), subtrees: map[string]map[string]any{
		"fabric.mynetwork.ordering": {"tlsenabled": false},
	}}
	require.NoError(t, CheckRemovedConfigKeys(network, "fsc"),
		"the node check must not see a network key")
	require.NoError(t, CheckRemovedConfigKeys(network, "fabric.mynetwork."),
		"nor find one by being handed a network prefix")
}
