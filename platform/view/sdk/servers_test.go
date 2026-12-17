/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	viewgrpcserver "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/grpc/server"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/operations"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// fakeServer is a WebServer whose Start returns startErr, whose Stop returns stopErr, and
// which records Start and Stop.
type fakeServer struct {
	startErr  error
	stopErr   error
	startedFl atomic.Bool
	stoppedFl atomic.Bool
}

func newFakeServer() *fakeServer { return &fakeServer{} }

func (*fakeServer) RegisterHandler(_ string, _ http.Handler, _ web.ClientAuth) {}

func (f *fakeServer) Start() error {
	f.startedFl.Store(true)
	return f.startErr
}

func (f *fakeServer) Stop(context.Context) error {
	f.stoppedFl.Store(true)
	return f.stopErr
}

func (f *fakeServer) started() bool { return f.startedFl.Load() }
func (f *fakeServer) stopped() bool { return f.stoppedFl.Load() }

// servingGRPCServer is a GRPCServer whose Start returns serveErr when it is sent, or, once
// Stop is called, grpc.ErrServerStopped, as a grpc.Server stopped before Serve does.
type servingGRPCServer struct {
	fakeGRPCServer
	serveErr  chan error
	stopOnce  sync.Once
	stopCh    chan struct{}
	stoppedFl atomic.Bool
}

func newServingGRPCServer() *servingGRPCServer {
	return &servingGRPCServer{serveErr: make(chan error), stopCh: make(chan struct{})}
}

func (g *servingGRPCServer) Start() error {
	select {
	case err := <-g.serveErr:
		return err
	case <-g.stopCh:
		return grpc.ErrServerStopped
	}
}

func (g *servingGRPCServer) Stop(context.Context) error {
	g.stopOnce.Do(func() {
		g.stoppedFl.Store(true)
		close(g.stopCh)
	})
	return nil
}

func TestStartServe_StartFailureReturnsError(t *testing.T) {
	t.Parallel()
	boom := errors.New("address already in use")

	t.Run("web server", func(t *testing.T) {
		t.Parallel()
		ws, own, gs := &fakeServer{startErr: boom}, newFakeServer(), newServingGRPCServer()
		stop, err := startServe(t.Context(), gs, ws, operationsServer{Own: own}, nil, &grpcStoppedGate{})
		require.ErrorIs(t, err, boom)
		require.ErrorContains(t, err, "failed starting web server")
		require.Nil(t, stop)
		require.False(t, own.started(), "nothing after the failed server starts")
		require.True(t, ws.stopped())
		require.True(t, own.stopped())
		require.True(t, gs.stoppedFl.Load(), "the gRPC listener is released")
	})

	t.Run("metrics server", func(t *testing.T) {
		t.Parallel()
		ws, own := newFakeServer(), &fakeServer{startErr: boom}
		_, err := startServe(t.Context(), nil, ws, operationsServer{Own: own}, nil, &grpcStoppedGate{})
		require.ErrorIs(t, err, boom)
		require.ErrorContains(t, err, "failed starting metrics server")
		require.True(t, ws.stopped(), "the web server that started is stopped")
	})
}

func TestStartServe_StopsEveryServer(t *testing.T) {
	t.Parallel()
	ws, own, gs := newFakeServer(), newFakeServer(), newServingGRPCServer()
	opsSystem, err := operations.NewOperationSystem(ws, operations.NewLogger(nil), &disabled.Provider{}, &operations.Options{Version: "1.0.0"})
	require.NoError(t, err)
	gate := &grpcStoppedGate{}

	stop, err := startServe(t.Context(), gs, ws, operationsServer{WebServer: ws, Own: own}, opsSystem, gate)
	require.NoError(t, err)
	require.True(t, ws.started())
	require.True(t, own.started())
	own.stopErr = errors.New("metrics server stuck")
	require.ErrorIs(t, stop(t.Context()), own.stopErr, "stop returns the servers' errors")
	require.NoError(t, stop(t.Context()), "a second call returns at once")

	require.True(t, ws.stopped())
	require.True(t, own.stopped())
	require.True(t, gs.stoppedFl.Load())
	require.Never(t, func() bool { _, notReady := gate.NotReady(); return notReady }, 200*time.Millisecond, 10*time.Millisecond,
		"a gRPC server stopped by stop is not a failure, whatever Start returns")
}

// A gRPC server whose Serve fails while the node runs leaves the process running and makes
// the node report not ready.
func TestStartServe_GRPCFailureReportsNotReady(t *testing.T) {
	t.Parallel()
	gs, gate := newServingGRPCServer(), &grpcStoppedGate{}
	stop, err := startServe(t.Context(), gs, newFakeServer(), operationsServer{}, nil, gate)
	require.NoError(t, err)
	defer func() { _ = stop(t.Context()) }()

	gs.serveErr <- errors.New("accept: too many open files")
	require.Eventually(t, func() bool { _, notReady := gate.NotReady(); return notReady }, 5*time.Second, 10*time.Millisecond)
	reason, _ := gate.NotReady()
	require.Equal(t, "grpc server stopped", reason)
}

func TestCheckTLSConfig(t *testing.T) {
	t.Parallel()

	t.Run("rejected removed keys", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  metrics:
    prometheus:
      tls: true
`)
		err := CheckTLSConfig(cs)
		require.ErrorContains(t, err, "configuration key [fsc.metrics.prometheus.tls] has been removed")
	})

	t.Run("invalid grpc tls", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  grpc:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - non-existent-ca.crt
`)
		err := CheckTLSConfig(cs)
		require.ErrorContains(t, err, "invalid fsc.grpc TLS configuration")
	})

	t.Run("invalid web tls", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  grpc:
    enabled: false
  web:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - non-existent-ca.crt
`)
		err := CheckTLSConfig(cs)
		require.ErrorContains(t, err, "invalid fsc.web TLS configuration")
	})

	t.Run("both disabled succeeds", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  grpc:
    enabled: false
  web:
    enabled: false
`)
		require.NoError(t, CheckTLSConfig(cs))
	})

	t.Run("both enabled with valid tls succeeds", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, `
fsc:
  tls:
    enabled: true
    cert:
      file: server.crt
    key:
      file: server.key
  grpc:
    enabled: true
    address: 127.0.0.1:0
  web:
    enabled: true
    address: 127.0.0.1:0
    tls:
      clientRootCAs:
        files:
          - ca.crt
  view:
    remote:
      enabled: true
      backends: [grpc, web]
`)
		require.NoError(t, CheckTLSConfig(cs))
	})

	for _, tc := range []struct{ name, address, wantErr string }{
		{name: "grpc enabled without address fails", wantErr: "fsc.grpc.enabled is true but fsc.grpc.address is not set"},
		{name: "grpc enabled with ip only fails", address: "\n    address: 127.0.0.1", wantErr: "invalid fsc.grpc.address [127.0.0.1]"},
		{name: "grpc enabled with port only fails", address: "\n    address: 20000", wantErr: "invalid fsc.grpc.address [20000]"},
		{name: "grpc enabled with ip and port succeeds", address: "\n    address: 127.0.0.1:20000"},
		{name: "grpc enabled with port and no host succeeds", address: "\n    address: :20000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// A node serving gRPC configures the remote view API on it.
			cs := configtest.ServiceFrom(t, "fsc:\n  grpc:\n    enabled: true"+tc.address+
				"\n  view:\n    remote:\n      enabled: true\n      backends: [grpc]\n  metrics:\n    clientAuthRequired: false\n")
			if tc.wantErr == "" {
				require.NoError(t, CheckTLSConfig(cs))
				return
			}
			require.ErrorContains(t, CheckTLSConfig(cs), tc.wantErr)
		})
	}

	t.Run("grpc disabled ignores a malformed address", func(t *testing.T) {
		t.Parallel()
		cs := configtest.ServiceFrom(t, "fsc:\n  grpc:\n    enabled: false\n    address: 20000\n  metrics:\n    clientAuthRequired: false\n")
		require.NoError(t, CheckTLSConfig(cs))
	})

	for _, tc := range []struct{ name, address, wantErr string }{
		{name: "web enabled without address fails", wantErr: "fsc.web.address is not set"},
		{name: "web enabled with port only fails", address: "\n    address: 20002", wantErr: "invalid fsc.web.address [20002]"},
		{name: "web enabled with port and no host succeeds", address: "\n    address: :20002"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true"+tc.address+"\n  metrics:\n    clientAuthRequired: false\n")
			if tc.wantErr == "" {
				require.NoError(t, CheckTLSConfig(cs))
				return
			}
			require.ErrorContains(t, CheckTLSConfig(cs), tc.wantErr)
		})
	}

	for _, tc := range []struct{ name, metrics, wantErr string }{
		{name: "explicit operations client auth the listener cannot verify fails", metrics: "    clientAuthRequired: true\n", wantErr: "fsc.web.tls listener never requests a client certificate"},
		{name: "defaulted operations client auth the listener cannot verify succeeds"},
		{name: "unresolvable metrics tls fails", metrics: "    clientAuthRequired: false\n    address: 127.0.0.1:0\n    tls:\n      enabled: true\n      cert:\n        file: missing.crt\n      key:\n        file: missing.key\n", wantErr: "invalid fsc.metrics configuration: failed resolving fsc.metrics.tls"},
		{name: "metrics tls without an address fails", metrics: "    clientAuthRequired: false\n    tls:\n      enabled: false\n", wantErr: "fsc.metrics.tls has no effect without fsc.metrics.address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs := configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true\n    address: 127.0.0.1:0\n  metrics:\n"+tc.metrics)
			if tc.wantErr == "" {
				require.NoError(t, CheckTLSConfig(cs))
				return
			}
			require.ErrorContains(t, CheckTLSConfig(cs), tc.wantErr)
		})
	}
}

type fakeViewManager struct{}

func (*fakeViewManager) NewView(string, []byte) (view.View, error) { return nil, nil }
func (*fakeViewManager) InitiateView(context.Context, view.View) (any, error) {
	return nil, nil
}

func (*fakeViewManager) InitiateContext(context.Context, view.View) (view.Context, error) {
	return nil, nil
}
func (*fakeViewManager) DeleteContext(string) {}

type fakeIdentityProvider struct{}

func (*fakeIdentityProvider) DefaultIdentity() view.Identity { return nil }
func (*fakeIdentityProvider) Clients() []view.Identity       { return nil }

// The probes are served on the web listener without a client certificate, and on any
// listener the SDK holds, including a replaced one.
func TestMountHealth(t *testing.T) {
	t.Parallel()
	cs := connstate.NewMetrics(&disabled.Provider{})
	cs.Tracker(connstate.Labels{Network: "net", Channel: "ch", Component: "delivery", Endpoint: "peer0:7051"}).Set(connstate.Connecting)

	ws, err := newWebServer(configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true\n    address: 127.0.0.1:0\n"))
	require.NoError(t, err)
	mountHealth(ws, cs, nil)
	require.NoError(t, ws.Start())
	t.Cleanup(func() { _ = ws.Stop(context.Background()) })
	addr := ws.(*web.Server).Addr()
	for path, want := range map[string]int{
		"/healthz": http.StatusOK,
		"/readyz":  http.StatusServiceUnavailable,
	} {
		resp, err := http.Get("http://" + addr + path)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, resp.StatusCode, path)
	}

	replaced := &recordingWebServer{}
	mountHealth(replaced, cs, nil)
	require.Equal(t, map[string]bool{"/healthz": false, "/readyz": false}, replaced.secure)
}

// flipGate is a readiness gate that is not ready until ready is set.
type flipGate struct {
	reason string
	ready  atomic.Bool
}

func (g *flipGate) NotReady() (string, bool) { return g.reason, !g.ready.Load() }

func notReadyGate(reason string) *flipGate { return &flipGate{reason: reason} }

// /readyz reports drain first, then the gates SDKs provide, then connection state; a nil gate is
// skipped. Not parallel: the migrating gate sits between drain and the SDK gates, and a parallel
// test opening a SQLite store would make it report first.
func TestMountHealthReadinessGates(t *testing.T) { //nolint:paralleltest // reads package-level migration state
	readyGate := &flipGate{reason: "app"}
	readyGate.ready.Store(true)
	for _, tc := range []struct { //nolint:paralleltest // see above
		name  string
		drain web.ReadinessGate
		gates []web.ReadinessGate
		want  string // "" is ready
	}{
		{name: "no gates"},
		{name: "app gate not ready", gates: []web.ReadinessGate{notReadyGate("app")}, want: "app"},
		{name: "drain wins", drain: notReadyGate("draining"), gates: []web.ReadinessGate{notReadyGate("app")}, want: "draining"},
		{name: "app gate ready", gates: []web.ReadinessGate{readyGate}},
		{name: "nil gate", gates: []web.ReadinessGate{nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := newHandlerServer()
			mountHealth(ws, connstate.NewMetrics(&disabled.Provider{}), tc.drain, tc.gates...)
			require.Equal(t, tc.want, ws.readyReason(t))
		})
	}
}

// A node whose gRPC server stopped serving reports "grpc server stopped", and "draining" once
// it also drains: draining comes first, so a deliberate shutdown is not reported as a gRPC
// failure. Not parallel, for the reason given at TestMountHealthReadinessGates.
func TestSDK_ReadinessGRPCStoppedAfterDraining(t *testing.T) { //nolint:paralleltest // reads package-level migration state
	d := &fakeDrain{}
	gs := newServingGRPCServer()
	ws := newHandlerServer()
	s := startSDK(t, sdkDeps{drain: d, grpcServer: gs, webServer: ws})
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	require.Empty(t, ws.readyReason(t))

	gs.serveErr <- errors.New("accept: too many open files")
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, "grpc server stopped", ws.readyReason(c))
	}, 5*time.Second, 10*time.Millisecond)

	d.drain()
	require.Equal(t, "draining", ws.readyReason(t))
}

// A gate provided into the "fsc-readiness-gates" group before Start, as an SDK does from its
// Install, holds /readyz at 503 with its reason until it is ready. Not parallel, for the reason
// given at TestMountHealthReadinessGates.
func TestSDK_ReadinessGateEntry(t *testing.T) { //nolint:paralleltest // reads package-level migration state
	gate := notReadyGate("tms not loaded")
	ws := newHandlerServer()
	s := startSDK(t, sdkDeps{webServer: ws, readinessGates: []web.ReadinessGate{gate}})
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	require.Equal(t, "tms not loaded", ws.readyReason(t))
	gate.ready.Store(true)
	require.Empty(t, ws.readyReason(t))
}

func TestCheckTLSConfigRejectsNegativeWebMaxRecvMsgSize(t *testing.T) {
	t.Parallel()
	err := CheckTLSConfig(configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true\n    address: 127.0.0.1:0\n    maxRecvMsgSize: -1\n"))
	require.ErrorContains(t, err, "fsc.web.maxRecvMsgSize")
}

// SDK.Install runs CheckTLSConfig before constructing any server, so a removed key stops the
// node with nothing listening; validate runs the same check.
func TestCheckTLSConfigRejectsRemovedViewTimeout(t *testing.T) {
	t.Parallel()
	err := CheckTLSConfig(configtest.ServiceFrom(t, "fsc:\n  web:\n    enabled: true\n    address: 127.0.0.1:0\n    viewTimeout: 10s\n"))
	require.ErrorContains(t, err, "fsc.web.viewtimeout")
	require.ErrorContains(t, err, "fsc.view.remote.timeout")
}

func TestNewViewServiceServer(t *testing.T) {
	t.Parallel()

	tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, configtest.ServiceFrom(t, ""))
	require.NoError(t, err)

	t.Run("with the default time window", func(t *testing.T) {
		t.Parallel()
		srv, err := newViewServiceServer(viewgrpcserver.RemoteConfig{TimeWindow: viewgrpcserver.DefaultCommandTimeWindow}, nil, nil, nil, tp.Default)
		require.NoError(t, err)
		require.NotNil(t, srv)
	})
}
