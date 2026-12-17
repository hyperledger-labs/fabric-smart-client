/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	p2pmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/p2p/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// fakeDrain is a drainState whose drain the test starts with drain().
type fakeDrain struct {
	mu       sync.Mutex
	draining bool
	onDrain  []func()
}

func (f *fakeDrain) Draining() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.draining
}

func (f *fakeDrain) TryTrack() (func(), bool) {
	if f.Draining() {
		return nil, false
	}
	return func() {}, true
}

func (f *fakeDrain) OnDrain(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onDrain = append(f.onDrain, fn)
}

func (f *fakeDrain) drain() {
	f.mu.Lock()
	f.draining = true
	fns := f.onDrain
	f.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// healthGRPCServer is a fakeGRPCServer that records SetNotServing.
type healthGRPCServer struct {
	*fakeGRPCServer
	notServing bool
}

func (h *healthGRPCServer) SetNotServing() { h.notServing = true }

// handlerServer is a fakeServer that keeps the handlers registered on it.
type handlerServer struct {
	*fakeServer
	mu       sync.Mutex
	handlers map[string]http.Handler
}

func newHandlerServer() *handlerServer {
	return &handlerServer{fakeServer: newFakeServer(), handlers: map[string]http.Handler{}}
}

func (h *handlerServer) RegisterHandler(path string, handler http.Handler, _ web.ClientAuth) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handlers[path] = handler
}

func (h *handlerServer) get(t *testing.T, path string) int {
	t.Helper()
	return h.serve(t, path).Code
}

// helperT is a *testing.T or the *assert.CollectT of an EventuallyWithT.
type helperT interface {
	require.TestingT
	Helper()
}

// readyReason returns the reason /readyz reports, or "" when it reports ready.
func (h *handlerServer) readyReason(t helperT) string {
	t.Helper()
	rec := h.serve(t, "/readyz")
	if rec.Code == http.StatusOK {
		return ""
	}
	var body struct{ Reason string }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body.Reason
}

func (h *handlerServer) serve(t helperT, path string) *httptest.ResponseRecorder {
	t.Helper()
	h.mu.Lock()
	handler := h.handlers[path]
	h.mu.Unlock()
	require.NotNil(t, handler, path)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// startSDK starts a view SDK with deps and returns it.
func startSDK(t *testing.T, deps sdkDeps) driver.SDK {
	t.Helper()
	registry := viewservice.NewServiceProvider()
	cfg := configtest.ServiceFrom(t, "")
	require.NoError(t, registry.RegisterService(cfg))
	s := Compose(registry, &Module{})
	c := s.Container()

	sess := &vmock.Session{}
	sess.ReceiveReturns(make(chan *view.Message))
	commMock := &p2pmock.CommLayer{}
	commMock.MasterSessionReturns(sess, nil)
	tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, cfg)
	require.NoError(t, err)
	wireSDKDeps(t, c, tp, commMock, deps)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, s.Start(ctx))
	return s
}

func TestSDK_DrainSetsHealthNotServingAndGate(t *testing.T) {
	t.Parallel()
	d := &fakeDrain{}
	gs := &healthGRPCServer{fakeGRPCServer: &fakeGRPCServer{}}
	ws := newHandlerServer()
	s := startSDK(t, sdkDeps{drain: d, grpcServer: gs, webServer: ws})
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	// Assert on the reason, not only the status: a parallel test opening a SQLite store can
	// make the process-wide migrating gate report 503 at any time.
	require.NotEqual(t, "draining", ws.readyReason(t))
	d.drain()
	require.True(t, gs.notServing)
	require.Equal(t, "draining", ws.readyReason(t))
	require.Equal(t, http.StatusOK, ws.get(t, "/healthz"))
}

// networkSDK wraps the view SDK as the Fabric SDK does: its Stop stops a network provider,
// which writes to the KVS, and then the SDK it wraps.
type networkSDK struct {
	driver.SDK
	kvs      *kvs.KVS
	writeErr error
}

func (n *networkSDK) Stop(ctx context.Context) error {
	n.writeErr = n.kvs.Put(ctx, "flushed", "v")
	return n.SDK.Stop(ctx)
}

// Node.Stop cancels the node context and then calls Stop on the outermost SDK. A network
// provider that writes to the KVS while it stops finds it open, because the view SDK closes the
// KVS only in its own Stop, which the wrapper calls last.
func TestSDK_StopOrder(t *testing.T) {
	t.Parallel()
	cs := configtest.ServiceFrom(t, "")
	kvsInst, err := kvs.NewFromConfig(t.Context(), cs, newMuxDriver(t, cs, memory.NewNamedDriver(sqlite.NewDBProvider())))
	require.NoError(t, err)

	registry := viewservice.NewServiceProvider()
	require.NoError(t, registry.RegisterService(cs))
	viewSDK := Compose(registry, &Module{})
	c := viewSDK.Container()
	outer := &networkSDK{SDK: viewSDK, kvs: kvsInst}
	sess := &vmock.Session{}
	sess.ReceiveReturns(make(chan *view.Message))
	commMock := &p2pmock.CommLayer{}
	commMock.MasterSessionReturns(sess, nil)
	tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, cs)
	require.NoError(t, err)
	wireSDKDeps(t, c, tp, commMock, sdkDeps{kvs: kvsInst})

	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, outer.Start(ctx))
	cancel() // as Node.Stop does before the teardown
	require.NoError(t, outer.Stop(context.Background()))

	require.NoError(t, outer.writeErr, "the KVS is open while the network provider stops")
	require.Error(t, kvsInst.Put(context.Background(), "k", "v"), "the view SDK closes the KVS last")
	require.NoError(t, viewSDK.Stop(context.Background()), "a second Stop does nothing")
}

func TestSDK_StopBeforeStart(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewServiceProvider()
	cfg := configtest.ServiceFrom(t, "")
	require.NoError(t, registry.RegisterService(cfg))
	require.NoError(t, Compose(registry, &Module{}).Stop(context.Background()))
}

func TestDrainGate(t *testing.T) {
	t.Parallel()
	d := &fakeDrain{}
	g := drainGate{Service: &fakeViewService{}, state: d}

	_, reason := g.NotReady()
	require.False(t, reason)
	_, err := g.ProcessCommand(t.Context(), &viewservicepb.SignedCommand{})
	require.Equal(t, codes.Unimplemented, status.Code(err), "passes through before the drain")

	d.drain()
	r, notReady := g.NotReady()
	require.True(t, notReady)
	require.Equal(t, "draining", r)
	_, err = g.ProcessCommand(t.Context(), &viewservicepb.SignedCommand{})
	require.Equal(t, codes.Unavailable, status.Code(err))
	require.Equal(t, codes.Unavailable, status.Code(g.StreamCommand(nil)))
}

// closeHost is a P2P host that records Close, which the comm layer calls when it stops.
type closeHost struct {
	commdriver.P2PHost
	closed chan struct{}
	once   sync.Once
}

func (*closeHost) PeerID() commdriver.PeerID                               { return "me" }
func (*closeHost) Start(context.Context, func(commdriver.P2PStream)) error { return nil }
func (h *closeHost) Close() error                                          { h.once.Do(func() { close(h.closed) }); return nil }
func (h *closeHost) NewHost(context.Context) (commdriver.P2PHost, error)   { return h, nil }
func (*closeHost) StreamHash(commdriver.StreamInfo) commdriver.StreamHash  { return "" }

// The comm layer outlives the node context: responders cancelled with it can still reply, and
// only Stop, after the servers, closes the host.
func TestSDK_CommStopsInStopNotOnCancel(t *testing.T) {
	t.Parallel()
	h := &closeHost{closed: make(chan struct{})}
	registry := viewservice.NewServiceProvider()
	cfg := configtest.ServiceFrom(t, "")
	commSvc, err := comm.NewService(h, nil, cfg, &disabled.Provider{})
	require.NoError(t, err)
	require.NoError(t, registry.RegisterService(cfg))
	s := Compose(registry, &Module{})
	c := s.Container()
	sess := &vmock.Session{}
	sess.ReceiveReturns(make(chan *view.Message))
	commMock := &p2pmock.CommLayer{}
	commMock.MasterSessionReturns(sess, nil)
	tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, cfg)
	require.NoError(t, err)
	wireSDKDeps(t, c, tp, commMock, sdkDeps{comm: commSvc})

	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, s.Start(ctx))
	require.Eventually(t, func() bool { _, err := commSvc.MasterSession(); return err == nil }, 5*time.Second, 10*time.Millisecond, "comm initializes")

	cancel()
	select {
	case <-h.closed:
		t.Fatal("the node context closed the comm host before Stop")
	case <-time.After(200 * time.Millisecond):
	}
	require.NoError(t, s.Stop(context.Background()))
	select {
	case <-h.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not close the comm host")
	}
}

// keptSpans is an in-memory exporter whose Shutdown keeps the spans, which the
// tracetest one resets.
type keptSpans struct{ *tracetest.InMemoryExporter }

func (keptSpans) Shutdown(context.Context) error { return nil }

// A span ended just before Stop is still in the batch processor's queue; Stop shuts the
// tracer provider down, which exports it.
func TestSDK_StopExportsBufferedSpans(t *testing.T) {
	t.Parallel()
	exporter := keptSpans{tracetest.NewInMemoryExporter()}
	base := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter, sdktrace.WithBatchTimeout(time.Hour)))

	registry := viewservice.NewServiceProvider()
	cfg := configtest.ServiceFrom(t, "")
	require.NoError(t, registry.RegisterService(cfg))
	s := Compose(registry, &Module{})
	c := s.Container()
	sess := &vmock.Session{}
	sess.ReceiveReturns(make(chan *view.Message))
	commMock := &p2pmock.CommLayer{}
	commMock.MasterSessionReturns(sess, nil)
	tp, err := newTracerProvider(t.Context(), &disabled.Provider{}, cfg)
	require.NoError(t, err)
	wireSDKDeps(t, c, tp, commMock)
	require.NoError(t, c.Provide(func() trace.TracerProvider { return base }, dig.Name("base-tracer-provider")))

	ctx, cancel := context.WithCancel(context.Background())
	require.NoError(t, s.Start(ctx))
	_, span := base.Tracer("test").Start(context.Background(), "last-op")
	span.End()
	require.Empty(t, exporter.GetSpans(), "the span waits in the batch processor")

	cancel()
	require.NoError(t, s.Stop(context.Background()))
	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, "last-op", spans[0].Name)
}
