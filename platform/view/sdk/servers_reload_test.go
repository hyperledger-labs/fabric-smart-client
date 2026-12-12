/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// servedLeaf returns the leaf certificate a fresh TLS handshake with addr gets. No SNI is sent
// (addr is an IP), which is the case where crypto/tls would prefer Certificates[0] over
// GetCertificate.
func servedLeaf(t *testing.T, addr string) []byte {
	t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // only the served certificate matters
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	return c.ConnectionState().PeerCertificates[0].Raw
}

// Both default listeners serve a certificate renewed on disk from a handshake after the next
// reload, and report its expiry.
func TestListenersServeReloadedCertificate(t *testing.T) {
	t.Parallel()
	cs, ca := configtest.ServiceWithCA(t, `
fsc:
  tls:
    enabled: true
    cert:
      file: server.crt
    key:
      file: server.key
    reloadInterval: 1s
  grpc:
    enabled: true
    address: 127.0.0.1:0
  web:
    enabled: true
    address: 127.0.0.1:0
`)
	ws, err := newWebServer(cs)
	require.NoError(t, err)
	require.NoError(t, ws.Start())
	t.Cleanup(func() { _ = ws.Stop(context.Background()) })
	gs, err := newGRPCServer(cs)
	require.NoError(t, err)
	go func() { _ = gs.Start() }()
	t.Cleanup(func() { _ = gs.Stop(context.Background()) })

	addrs := map[string]string{
		"web":  ws.(*server.Server).Addr(),
		"grpc": gs.(*grpcconn.Server).Address(),
	}
	before := servedLeaf(t, addrs["web"])

	kp, err := ca.NewServerCertKeyPair("127.0.0.1")
	require.NoError(t, err)
	dir := filepath.Dir(cs.TranslatePath("server.crt"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.crt"), kp.Cert, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "server.key"), kp.Key, 0o600))

	for name, addr := range addrs {
		require.Eventually(t, func() bool { return string(servedLeaf(t, addr)) != string(before) },
			5*time.Second, 50*time.Millisecond, "%s: renewed certificate after a reload", name)
	}
	b, _ := pem.Decode(kp.Cert)
	require.NotNil(t, b)
	renewed, err := x509.ParseCertificate(b.Bytes)
	require.NoError(t, err)

	gauges := map[string]*vmock.Gauge{}
	provider := &vmock.MetricsProvider{}
	provider.NewGaugeCalls(func(o metrics.GaugeOpts) metrics.Gauge {
		require.Equal(t, "fsc", o.Namespace)
		require.Equal(t, "tls", o.Subsystem)
		require.Equal(t, "cert_not_after", o.Name)
		parent := &vmock.Gauge{}
		parent.WithCalls(func(lv ...string) metrics.Gauge {
			g := &vmock.Gauge{}
			gauges[lv[1]] = g
			return g
		})
		return parent
	})
	reportCertExpiry(provider, gs, ws, nil)
	require.Len(t, gauges, 2, "no metrics label without an own operations listener")
	for _, name := range []string{"grpc", "web"} {
		g := gauges[name]
		require.Positive(t, g.SetCallCount(), name)
		require.Equal(t, renewed.NotAfter.Unix(), int64(g.SetArgsForCall(g.SetCallCount()-1)), name)
	}
}
