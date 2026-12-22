/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package operations

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"testing"

	"github.com/hyperledger/fabric-lib-go/common/flogging"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/buildinfo"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

func TestNewOptionsFromConfig(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		clientAuth string
		want       server.ClientAuth
	}{
		{name: "absent requires a client certificate", want: server.RequireClientCert},
		{name: "explicit true", clientAuth: "\n    clientAuthRequired: true", want: server.RequireClientCert},
		{name: "explicit false opts out", clientAuth: "\n    clientAuthRequired: false", want: server.NoClientAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := configtest.ServiceFrom(t, "fsc:\n  metrics:\n    provider: prometheus"+tc.clientAuth+"\n")
			opts, err := NewOptionsFromConfig(cs)
			require.NoError(t, err)
			require.NotNil(t, opts)
			require.Equal(t, "prometheus", opts.Metrics.Provider)
			require.Equal(t, buildinfo.Get().FSCVersion, opts.Version)
			require.Equal(t, tc.want, opts.ClientAuth)
			require.NotNil(t, NewLogger(opts.Logger))
		})
	}
}

// A value that is not a boolean fails the options instead of disabling the check.
func TestNewOptionsFromConfigRejectsNonBoolClientAuth(t *testing.T) {
	t.Parallel()

	_, err := NewOptionsFromConfig(configtest.ServiceFrom(t, "fsc:\n  metrics:\n    clientAuthRequired: yes\n"))
	require.ErrorContains(t, err, "invalid fsc.metrics.clientAuthRequired")
}

// An explicit true on a listener that never requests a client certificate fails the options.
func TestNewOptionsFromConfigRejectsUnsatisfiableClientAuth(t *testing.T) {
	t.Parallel()

	cs := configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true\n    address: 127.0.0.1:0\n  metrics:\n    clientAuthRequired: true\n")
	_, err := NewOptionsFromConfig(cs)
	require.ErrorContains(t, err, "fsc.metrics.clientAuthRequired is true, but the fsc.web.tls listener never requests a client certificate")
}

// mtlsWeb is a web listener that requests client certificates signed by ca.crt.
const mtlsWeb = "  web:\n    enabled: true\n    tls:\n      enabled: true\n      cert:\n        file: server.crt\n      key:\n        file: server.key\n      clientRootCAs:\n        files:\n          - ca.crt\n"

// TestLogspecClientAuth sends a PUT /logspec to an operations system wired from
// configuration: without a client certificate it is rejected unless
// fsc.metrics.clientAuthRequired is explicitly false.
func TestLogspecClientAuth(t *testing.T) { //nolint:paralleltest // mutates the process-wide flogging.Global spec
	original := flogging.Global.Spec()
	t.Cleanup(func() { _ = flogging.Global.ActivateSpec(original) })
	const injected = "fatal"

	for _, tc := range []struct { //nolint:paralleltest // subtests share flogging.Global
		name        string
		config      string
		clientCert  bool
		wantStatus  int
		wantApplied bool
	}{
		{
			name:       "absent, on a listener that requests client certificates",
			config:     mtlsWeb,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "absent, client presents a certificate",
			config:      mtlsWeb,
			clientCert:  true,
			wantStatus:  http.StatusNoContent,
			wantApplied: true,
		},
		{
			name:       "absent, on a plaintext listener",
			config:     "  web:\n    enabled: true\n",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "explicit false, on a plaintext listener",
			config:      "  web:\n    enabled: true\n  metrics:\n    clientAuthRequired: false\n",
			wantStatus:  http.StatusNoContent,
			wantApplied: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, ca := configtest.ServiceWithCA(t, "fsc:\n"+tc.config)
			// The baseline is taken after configtest.ServiceWithCA, whose logging.Init resets the spec.
			baseline := flogging.Global.Spec()
			require.NotEqual(t, injected, baseline)
			opts, err := NewOptionsFromConfig(cs)
			require.NoError(t, err)
			tlsOpts, err := tlsconfig.ResolveServer(cs, tlsconfig.WebKey)
			require.NoError(t, err)
			srv := server.NewServer(server.Options{ListenAddress: "127.0.0.1:0", TLS: tlsOpts})
			require.NoError(t, srv.Start())
			t.Cleanup(func() { _ = srv.Stop(context.Background()) })
			_, err = NewOperationSystem(srv, NewLogger(opts.Logger), &disabled.Provider{}, opts)
			require.NoError(t, err)

			// The client trusts the server and presents a certificate only when clientCert is set.
			scheme, client := "http", http.DefaultClient
			if tlsOpts.UseTLS {
				roots := x509.NewCertPool()
				require.True(t, roots.AppendCertsFromPEM(tlsOpts.ClientRootCAs[0]), "ca.crt signs the server certificate too")
				cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
				if tc.clientCert {
					kp, err := ca.NewClientCertKeyPair()
					require.NoError(t, err)
					cert, err := tls.X509KeyPair(kp.Cert, kp.Key)
					require.NoError(t, err)
					cfg.Certificates = []tls.Certificate{cert}
				}
				scheme = "https"
				client = &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}}
			}
			req, err := http.NewRequest(http.MethodPut, scheme+"://"+srv.Addr()+"/logspec", bytes.NewBufferString(`{"spec":"`+injected+`"}`))
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tc.wantStatus, resp.StatusCode)
			want := baseline
			if tc.wantApplied {
				want = injected
			}
			require.Equal(t, want, flogging.Global.Spec())
		})
	}
}
