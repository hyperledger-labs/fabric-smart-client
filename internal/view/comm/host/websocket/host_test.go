/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket_test

import (
	"context"
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/routing"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/ws"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

type failingStreamProvider struct{ noopStreamProvider }

func (*failingStreamProvider) NewClientStream(context.Context, driver.StreamInfo, driver.PeerID, *tls.Config) (driver.P2PStream, error) {
	return nil, errors.New("dial refused")
}

func TestHostNewStream(t *testing.T) {
	t.Parallel()
	router := routing.StaticIDRouter{"peer": {"127.0.0.1:1", "127.0.0.1:2"}}
	h, err := websocket.NewHost("self",
		routing.NewServiceDiscovery(router, routing.AlwaysFirst()),
		&failingStreamProvider{}, &mockConfig{}, nil)
	require.NoError(t, err)

	_, err = h.NewStream(t.Context(), driver.StreamInfo{RemotePeerID: "unknown"})
	require.ErrorContains(t, err, "no address found for peer [unknown]")

	_, err = h.NewStream(t.Context(), driver.StreamInfo{RemotePeerID: "peer"})
	require.ErrorContains(t, err, "dial refused")
}

// ctxRecordingDiscovery records the context Lookup is called with.
type ctxRecordingDiscovery struct{ ctx context.Context }

func (d *ctxRecordingDiscovery) Lookup(ctx context.Context, _ driver.PeerID) driver.PeerIPAddress {
	d.ctx = ctx
	return ""
}

func TestHostNewStreamLooksUpUnderItsContext(t *testing.T) {
	t.Parallel()
	discovery := &ctxRecordingDiscovery{}
	h, err := websocket.NewHost("self", discovery, &failingStreamProvider{}, &mockConfig{}, nil)
	require.NoError(t, err)

	_, err = h.NewStream(t.Context(), driver.StreamInfo{RemotePeerID: "peer"})
	require.Error(t, err)
	require.Same(t, t.Context(), discovery.ctx)
}

func TestHostFactoryRequiresMutualTLS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPEM, keyPEM, err := websocket.GenerateTestCert("node")
	require.NoError(t, err)
	certFile, keyFile := filepath.Join(dir, "n.crt"), filepath.Join(dir, "n.key")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))

	newFactory := func(cfg websocket.Config) interface {
		NewHost(context.Context) (driver.P2PHost, error)
	} {
		es := &mockEndpointService{}
		discovery := routing.NewServiceDiscovery(routing.NewEndpointServiceIDRouter(es), routing.AlwaysFirst())
		sp := ws.NewMultiplexedProvider(noop.NewTracerProvider(), &disabled.Provider{}, 0)
		t.Cleanup(func() { _ = sp.Close() })
		return websocket.NewHostFactory(cfg, es, discovery, sp)
	}

	_, err = newFactory(&mockConfig{certPath: certFile}).NewHost(t.Context())
	require.ErrorContains(t, err, "requires TLS and mutual TLS configuration")

	cfg, err := websocket.NewConfigFromProperties("127.0.0.1:0", keyFile, certFile, nil, nil, false, 0, nil)
	require.NoError(t, err)
	_, err = newFactory(cfg).NewHost(t.Context())
	require.ErrorContains(t, err, "requires mutual TLS (client certificates)")

	_, err = newFactory(&mockConfig{certPath: filepath.Join(dir, "missing.crt")}).NewHost(t.Context())
	require.ErrorContains(t, err, "failed to load identity")
}

type retiringStreamProvider struct {
	noopStreamProvider
	retired []driver.PeerID
}

func (p *retiringStreamProvider) Retire(peerID driver.PeerID) {
	p.retired = append(p.retired, peerID)
}

// The comm layer retires a draining peer's connections through the host the factory returns,
// so that host must reach the stream provider's Retire.
func TestHostFactoryHostRetires(t *testing.T) {
	t.Parallel()
	cfg, _ := newTestNode(t, "alice")
	sp := &retiringStreamProvider{}
	h, err := websocket.NewHostFactory(cfg, &mockEndpointService{}, nil, sp).NewHost(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	r, ok := h.(driver.RetiringHost)
	require.True(t, ok, "host %T does not implement driver.RetiringHost", h)
	r.Retire("bob")
	require.Equal(t, []driver.PeerID{"bob"}, sp.retired)
}
