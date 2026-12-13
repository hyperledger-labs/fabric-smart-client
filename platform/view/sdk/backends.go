/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"cmp"
	"context"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	viewgrpcserver "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/grpc/server"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/web"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
	webserver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// backendsGroup is the dig group the SDK collects backends from.
const backendsGroup = "view-remote-backends"

// backend serves the remote view API on one transport. The SDK mounts the backends that
// fsc.view.remote.backends lists, in list order, during Start and before any listener
// starts serving.
//
// The SDK constructs every backend in the group to read its name, listed or not, so a
// backend's constructor must be free of side effects; Mount acquires what it needs.
type backend interface {
	// Name is the name fsc.view.remote.backends lists the backend under.
	Name() string
	// Mount makes svc reachable on the backend's transport. It is called at most once.
	Mount(svc viewgrpcserver.Service) error
}

// grpcBackend serves the view service on the fsc.grpc listener.
type grpcBackend struct{ server GRPCServer }

func newGRPCBackend(server GRPCServer) backend { return &grpcBackend{server: server} }

func (*grpcBackend) Name() string { return "grpc" }

func (b *grpcBackend) Mount(svc viewgrpcserver.Service) error {
	if b.server == nil {
		return errors.New("fsc.grpc listener is not enabled")
	}
	viewservicepb.RegisterViewServiceServer(b.server, svc)
	return nil
}

// webBackend serves the view service's HTTP binding on the fsc.web listener. The routes do
// not require a client certificate: the signed command authenticates the caller, as on gRPC.
type webBackend struct {
	server  WebServer
	timeout time.Duration
	// maxRecv is the largest request body or WebSocket message the routes read
	// (fsc.web.maxRecvMsgSize).
	maxRecv int
}

func newWebBackend(server WebServer, c driver.ConfigService) backend {
	return &webBackend{
		server:  server,
		timeout: viewgrpcserver.RemoteViewTimeout(c),
		maxRecv: cmp.Or(c.GetInt(webMaxRecvMsgSizeKey), viewservicepb.DefaultHTTPMaxRecvMsgSize),
	}
}

func (*webBackend) Name() string { return "web" }

func (b *webBackend) Mount(svc viewgrpcserver.Service) error {
	b.server.RegisterHandler(viewservicepb.ProcessCommandHTTPPath,
		otelhttp.NewHandler(web.NewProcessCommandHandler(svc, b.maxRecv, b.timeout), "view-service-process-command"), webserver.NoClientAuth)
	b.server.RegisterHandler(viewservicepb.StreamCommandHTTPPath,
		otelhttp.NewHandler(web.NewStreamCommandHandler(svc, b.maxRecv), "view-service-stream-command"), webserver.NoClientAuth)
	return nil
}

// mountBackends mounts the backends cfg lists on svc, in list order. It mounts nothing when
// the remote view API is disabled. Two backends with the same name, or a listed name no
// backend has, fail before anything is mounted.
func mountBackends(cfg viewgrpcserver.RemoteConfig, backends []backend, svc viewgrpcserver.Service) error {
	if !cfg.Enabled {
		return nil
	}
	byName := make(map[string]backend, len(backends))
	for _, b := range backends {
		if _, dup := byName[b.Name()]; dup {
			return errors.Errorf("two backends named [%s] are installed", b.Name())
		}
		byName[b.Name()] = b
	}
	listed := make([]backend, len(cfg.Backends))
	for i, name := range cfg.Backends {
		b, ok := byName[name]
		if !ok {
			return errors.Errorf("[%s] lists [%s], but no backend of that name is installed", viewgrpcserver.RemoteBackendsKey, name)
		}
		listed[i] = b
	}
	for _, b := range listed {
		if err := b.Mount(svc); err != nil {
			return errors.WithMessagef(err, "failed mounting backend [%s]", b.Name())
		}
	}
	return nil
}

// drainState is the view manager's drain, as the SDK uses it.
type drainState interface {
	Draining() bool
	TryTrack() (done func(), ok bool)
	OnDrain(f func())
}

// errDraining is the gRPC Unavailable status a view-API command gets while the node drains;
// the client should retry on another replica.
var errDraining = status.Error(codes.Unavailable, "node is draining")

// drainGate wraps the view service so that new commands are refused with errDraining while the
// node drains, and reports the drain as a readiness gate. A command it admits counts as running
// until it returns, from before its header and policy checks, so the drain waits for it.
type drainGate struct {
	viewgrpcserver.Service
	state drainState
}

func (g drainGate) ProcessCommand(ctx context.Context, sc *viewservicepb.SignedCommand) (*viewservicepb.SignedCommandResponse, error) {
	done, ok := g.state.TryTrack()
	if !ok {
		return nil, errDraining
	}
	defer done()
	return g.Service.ProcessCommand(ctx, sc)
}

func (g drainGate) StreamCommand(server viewservicepb.ViewService_StreamCommandServer) error {
	done, ok := g.state.TryTrack()
	if !ok {
		return errDraining
	}
	defer done()
	return g.Service.StreamCommand(server)
}

// NotReady reports "draining" while the node drains.
func (g drainGate) NotReady() (string, bool) { return "draining", g.state.Draining() }
