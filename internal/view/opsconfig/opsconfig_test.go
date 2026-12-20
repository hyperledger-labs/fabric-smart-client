/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package opsconfig_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/opsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

func TestResolveListener(t *testing.T) {
	t.Parallel()

	t.Run("shares the web listener without an address", func(t *testing.T) {
		t.Parallel()
		addr, tlsOpts, err := opsconfig.ResolveListener(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    provider: prometheus\n"))
		require.NoError(t, err)
		require.Empty(t, addr)
		require.False(t, tlsOpts.UseTLS)
	})

	t.Run("tls without an address", func(t *testing.T) {
		t.Parallel()
		_, _, err := opsconfig.ResolveListener(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    tls:\n      enabled: false\n"))
		require.ErrorContains(t, err, "fsc.metrics.tls has no effect without fsc.metrics.address")
	})

	t.Run("own address", func(t *testing.T) {
		t.Parallel()
		addr, _, err := opsconfig.ResolveListener(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    address: 127.0.0.1:0\n"))
		require.NoError(t, err)
		require.Equal(t, "127.0.0.1:0", addr)
	})

	t.Run("unresolvable tls", func(t *testing.T) {
		t.Parallel()
		_, _, err := opsconfig.ResolveListener(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    address: 127.0.0.1:0\n    tls:\n      enabled: true\n"))
		require.ErrorContains(t, err, "failed resolving fsc.metrics.tls")
	})
}

func TestResolveClientAuthRejectsNonBool(t *testing.T) {
	t.Parallel()

	for _, v := range []string{"", "null", "~", `""`, "yes", "on", "ture", "[true]"} {
		t.Run(v, func(t *testing.T) {
			t.Parallel()
			_, _, err := opsconfig.ResolveClientAuth(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    clientAuthRequired: "+v+"\n"))
			require.ErrorContains(t, err, "invalid fsc.metrics.clientAuthRequired")
		})
	}
}

// A listener that never requests a client certificate makes a required one unsatisfiable:
// an explicit true is an error, a defaulted one a warning naming the endpoints it closes.
func TestResolveClientAuth(t *testing.T) {
	t.Parallel()

	const (
		tlsOn   = "  tls:\n    enabled: true\n    cert:\n      file: server.crt\n    key:\n      file: server.key\n"
		webOn   = "  web:\n    enabled: true\n    address: 127.0.0.1:0\n"
		rootCAs = "    tls:\n      clientRootCAs:\n        files:\n          - ca.crt\n"
		on      = "  metrics:\n    clientAuthRequired: true\n"
	)
	for _, tc := range []struct {
		name, yaml, wantWarn, wantErr string
		want                          server.ClientAuth
	}{
		{name: "plaintext web listener", yaml: webOn, want: server.RequireClientCert, wantWarn: "defaults to true, but the fsc.web.tls listener never requests a client certificate, so /logspec will reject"},
		{name: "plaintext web listener, prometheus", yaml: webOn + "  metrics:\n    provider: prometheus\n", want: server.RequireClientCert, wantWarn: "so /metrics and /logspec will reject"},
		{name: "plaintext web listener with client root CAs", yaml: webOn + "    tls:\n      enabled: false\n      clientRootCAs:\n        files:\n          - ca.crt\n", want: server.RequireClientCert, wantWarn: "fsc.web.tls listener never requests"},
		{name: "tls web listener without client root CAs", yaml: tlsOn + webOn, want: server.RequireClientCert, wantWarn: "fsc.web.tls listener never requests"},
		{name: "plaintext web listener, explicit true", yaml: webOn + on, wantErr: "fsc.metrics.clientAuthRequired is true, but the fsc.web.tls listener never requests a client certificate, so /logspec would reject"},
		{name: "tls web listener without client root CAs, explicit true", yaml: tlsOn + webOn + on, wantErr: "fsc.web.tls listener never requests"},
		{name: "tls web listener with client root CAs", yaml: tlsOn + webOn + rootCAs, want: server.RequireClientCert},
		{name: "tls web listener with client root CAs, explicit true", yaml: tlsOn + webOn + rootCAs + on, want: server.RequireClientCert},
		{name: "plaintext web listener, explicit false", yaml: webOn + "  metrics:\n    clientAuthRequired: false\n", want: server.NoClientAuth},
		{name: "no listener", yaml: "  web:\n    enabled: false\n", want: server.RequireClientCert},
		{name: "plaintext metrics listener", yaml: tlsOn + webOn + rootCAs + "  metrics:\n    address: 127.0.0.1:0\n    tls:\n      enabled: false\n", want: server.RequireClientCert, wantWarn: "fsc.metrics.tls listener never requests"},
		{name: "plaintext metrics listener, explicit true", yaml: tlsOn + webOn + rootCAs + on + "    address: 127.0.0.1:0\n    tls:\n      enabled: false\n", wantErr: "fsc.metrics.tls listener never requests"},
		{name: "metrics listener with client root CAs", yaml: tlsOn + "  metrics:\n    address: 127.0.0.1:0\n" + rootCAs, want: server.RequireClientCert},
		{name: "unresolvable listener TLS", yaml: "  tls:\n    enabled: true\n" + webOn, wantErr: "failed resolving fsc.web.tls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := configtest.ServiceFrom(t, "fsc:\n"+tc.yaml)
			got, warning, err := opsconfig.ResolveClientAuth(cs)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			if tc.wantWarn == "" {
				require.Empty(t, warning)
			} else {
				require.Contains(t, warning, tc.wantWarn)
			}
		})
	}
}
