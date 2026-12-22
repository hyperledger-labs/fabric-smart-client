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

	"go.uber.org/dig"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/opsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/grpc/server"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/operations"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// webMaxRecvMsgSizeKey is the largest request body or WebSocket message, in bytes, the web
// listener's view routes read; 0 or unset means viewservicepb.DefaultHTTPMaxRecvMsgSize.
const webMaxRecvMsgSizeKey = "fsc.web.maxRecvMsgSize"

// WebServer is the fsc.web listener. Components mount HTTP handlers on it; a handler
// registered with any web.ClientAuth other than web.NoClientAuth requires a verified client
// certificate. The SDK starts and stops it with the node: Start
// returns once the listener serves, or with the error that prevents it; Stop returns once
// in-flight handlers have returned, or with an error when ctx is done first, and closes the
// listener even when ctx is already done. A replacement reports the expiry of its TLS
// certificate as fsc_tls_cert_not_after only if it has a ReportCertExpiry(metrics.Gauge)
// method.
type WebServer interface {
	// RegisterHandler mounts handler at pattern with client authentication auth.
	RegisterHandler(pattern string, handler http.Handler, auth web.ClientAuth)
	// Start starts serving, as described for [WebServer].
	Start() error
	// Stop stops serving, as described for [WebServer].
	Stop(ctx context.Context) error
}

// GRPCServer is the fsc.grpc listener. Components register gRPC services on it before the
// SDK starts it with the node. Start serves until Stop and returns an error if it stops
// serving otherwise; Stop returns once in-flight handlers have returned, or with an error when
// ctx is done first, and closes the listener even when ctx is already done. Like a
// [WebServer], a replacement reports its certificate expiry only if it has a
// ReportCertExpiry(metrics.Gauge) method.
type GRPCServer interface {
	grpc.ServiceRegistrar
	// Start serves until Stop, as described for [GRPCServer].
	Start() error
	// Stop stops serving, as described for [GRPCServer].
	Stop(ctx context.Context) error
}

// nopWebServer is the fsc.web listener of a node with fsc.web.enabled false: it mounts
// nothing and serves nothing.
type nopWebServer struct{}

func (nopWebServer) RegisterHandler(string, http.Handler, web.ClientAuth) {}
func (nopWebServer) Start() error                                         { return nil }
func (nopWebServer) Stop(context.Context) error                           { return nil }

// webServerConstructor builds the fsc.web listener from the node's configuration. The SDK
// calls it only when fsc.web.enabled is true. A constructor returns an error or a usable
// server, never a nil pointer of its own type.
type webServerConstructor func(driver.ConfigService) (WebServer, error)

// grpcServerConstructor builds the fsc.grpc listener from the node's configuration. The SDK
// calls it only when fsc.grpc.enabled is true.
type grpcServerConstructor func(driver.ConfigService) (GRPCServer, error)

// enabledWebServer returns the fsc.web listener built by ctor, or a no-op server, without calling
// ctor, when fsc.web.enabled is false: the operations endpoints register on it either way.
func enabledWebServer(ctor webServerConstructor, c driver.ConfigService) (WebServer, error) {
	if !c.GetBool("fsc.web.enabled") {
		logger.Info("web server not enabled")
		return nopWebServer{}, nil
	}
	s, err := ctor(c)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("fsc.web.enabled is true but the webServerConstructor returned no server")
	}
	logger.Infof("fsc.web served by %T", s)
	return s, nil
}

// enabledGRPCServer returns the fsc.grpc listener built by ctor, or nil, without calling ctor,
// when fsc.grpc.enabled is false.
func enabledGRPCServer(ctor grpcServerConstructor, c driver.ConfigService) (GRPCServer, error) {
	if !c.GetBool("fsc.grpc.enabled") {
		logger.Info("grpc server not enabled")
		return nil, nil
	}
	s, err := ctor(c)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("fsc.grpc.enabled is true but the grpcServerConstructor returned no server")
	}
	logger.Infof("fsc.grpc served by %T", s)
	return s, nil
}

// CheckTLSConfig resolves and validates the TLS of every enabled fsc listener, including
// the operations one, and the operations endpoints' client authentication, requires a
// host:port fsc.grpc.address and fsc.web.address when their listeners are enabled, checks
// fsc.view.remote (server.LoadRemoteConfig), and rejects removed configuration keys, without
// binding any address. It returns an error naming the offending key, which makes a core.yaml
// checkable without starting a node.
func CheckTLSConfig(configService driver.ConfigService) error {
	if err := tlsconfig.CheckRemovedConfigKeys(configService, "fsc"); err != nil {
		return err
	}
	// Gated per service: a disabled listener's block is not this node's problem, and
	// failing on it would make `validate` reject a configuration that runs fine.
	if configService.GetBool("fsc.grpc.enabled") {
		if _, err := grpcconn.ListenAddress(configService, "fsc.grpc"); err != nil {
			return err
		}
		if _, err := grpcServerConfig(configService); err != nil {
			return errors.WithMessage(err, "invalid fsc.grpc TLS configuration")
		}
	}
	if configService.GetBool("fsc.web.enabled") {
		if _, err := grpcconn.ListenAddress(configService, "fsc.web"); err != nil {
			return err
		}
		if n := configService.GetInt(webMaxRecvMsgSizeKey); n < 0 {
			return errors.Errorf("[%s] must not be negative, got [%d]", webMaxRecvMsgSizeKey, n)
		}
		if _, err := tlsconfig.ResolveServer(configService, tlsconfig.WebKey); err != nil {
			return errors.WithMessage(err, "invalid fsc.web TLS configuration")
		}
	}
	if _, _, err := opsconfig.ResolveListener(configService); err != nil {
		return errors.WithMessage(err, "invalid fsc.metrics configuration")
	}
	if _, _, err := opsconfig.ResolveClientAuth(configService); err != nil {
		return err
	}
	_, err := server.LoadRemoteConfig(configService)
	return err
}

// newWebServer is the default webServerConstructor: web.NewFromConfig.
func newWebServer(c driver.ConfigService) (WebServer, error) {
	s, err := web.NewFromConfig(c)
	if err != nil {
		return nil, err // an untyped nil, not a nil *web.Server in the interface
	}
	return s, nil
}

// mountHealth serves /healthz and /readyz on the web listener. Readiness is taken, in this
// order, from drain (reason "draining", nil when the node cannot drain), from a store running
// schema steps (reason "migrating"), from gates, which the SDK passes as its own gRPC gate
// (reason "grpc server stopped") followed by those SDKs provide (see ReadinessGateEntry), and
// then from connStates. The probes skip the client-certificate check of the view endpoints, but
// not the listener's TLS handshake. They are mounted by the SDK rather than by a
// webServerConstructor, so a replaced listener serves them too; a disabled listener is a no-op
// server.
func mountHealth(ws WebServer, connStates *connstate.Metrics, drain web.ReadinessGate, gates ...web.ReadinessGate) {
	ws.RegisterHandler("/healthz", http.HandlerFunc(web.Healthz), web.NoClientAuth)
	ws.RegisterHandler("/readyz", web.Readyz(connStates, append([]web.ReadinessGate{drain, migratingGate{}}, gates...)...), web.NoClientAuth)
}

// operationsServer is the listener the operations endpoints (/metrics, /logspec) are served
// on. Own is non-nil when fsc.metrics.address gave them a listener of their own, which the
// SDK is then responsible for starting; when it is nil the endpoints share the web listener.
type operationsServer struct {
	WebServer
	// Own is the listener this SDK must start, non-nil only when fsc.metrics.address gave the
	// operations endpoints one of their own.
	Own WebServer
}

// newOperationsServer returns the listener for the operations endpoints: a listener of their
// own when fsc.metrics.address is set, resolving fsc.metrics.tls independently of fsc.web so a
// plaintext metrics endpoint behind a TLS web listener is expressible, and webServer otherwise
// (see opsconfig.ResolveListener).
func newOperationsServer(configService driver.ConfigService, webServer WebServer) (operationsServer, error) {
	addr, tlsOpts, err := opsconfig.ResolveListener(configService)
	if err != nil {
		return operationsServer{}, err
	}
	if addr == "" {
		return operationsServer{WebServer: webServer}, nil
	}
	logger.Infof("metrics listener on [%s] TLS: enabled=%v clientAuth=%v",
		addr, tlsOpts.UseTLS, tlsOpts.RequireClientCert)

	own := web.NewServer(web.Options{ListenAddress: addr, TLS: tlsOpts})
	return operationsServer{WebServer: own, Own: own}, nil
}

// startServe starts the web server, the metrics server when the operations endpoints have
// a listener of their own, and the operations system, in that order; each Start returns once
// it serves. On the first error it calls stop with ctx and returns the error, wrapped with the
// server's name. Then it serves the gRPC server, if any, in a goroutine. An error from it
// before stop is called is logged and makes grpcGate report the node not ready.
//
// stop stops every server, started or not, and returns once their in-flight handlers have
// returned or ctx is done, so the caller can then release what the handlers use, and returns
// the servers' errors joined. stop runs once; later calls return nil at once.
func startServe(ctx context.Context, grpcServer GRPCServer, webServer WebServer, ops operationsServer, operationsSystem *operations.System, grpcGate *grpcStoppedGate) (stop func(ctx context.Context) error, err error) {
	var stopping atomic.Bool
	var once sync.Once
	stop = func(ctx context.Context) error {
		var errs []error
		stopOne := func(name string, f func() error) {
			logger.Infof("%s stopping...", name)
			if err := f(); err != nil {
				logger.Errorf("failed stopping %s [%s]", name, err)
				errs = append(errs, errors.WithMessagef(err, "failed stopping %s", name))
			}
			logger.Infof("%s stopping...done", name)
		}
		once.Do(func() {
			stopping.Store(true)
			stopOne("web server", func() error { return webServer.Stop(ctx) })
			if ops.Own != nil {
				stopOne("metrics server", func() error { return ops.Own.Stop(ctx) })
			}
			if grpcServer != nil {
				stopOne("grpc server", func() error { return grpcServer.Stop(ctx) })
			}
			if operationsSystem != nil {
				stopOne("operations system", operationsSystem.Stop)
			}
		})
		return errors.Join(errs...)
	}

	logger.Info("starting web server...")
	if err := webServer.Start(); err != nil {
		_ = stop(ctx) // the start error is the one to report
		return nil, errors.Wrap(err, "failed starting web server")
	}
	// Started only when it is a listener of our own; otherwise the web server serves these
	// endpoints.
	if ops.Own != nil {
		logger.Info("starting metrics server...")
		if err := ops.Own.Start(); err != nil {
			_ = stop(ctx) // the start error is the one to report
			return nil, errors.Wrap(err, "failed starting metrics server")
		}
	}
	if operationsSystem != nil {
		logger.Info("starting operations system...")
		if err := operationsSystem.Start(); err != nil {
			_ = stop(ctx) // the start error is the one to report
			return nil, errors.Wrap(err, "failed starting operations system")
		}
	}

	if grpcServer != nil {
		go func() {
			logger.Info("starting grpc server...")
			// Serve returns an error when Stop comes first; only an error before stop counts.
			if err := grpcServer.Start(); err != nil && !stopping.Load() {
				logger.Errorf("grpc server stopped serving, the node reports not ready: %s", err)
				grpcGate.fail()
			}
		}()
	}
	return stop, nil
}

// grpcStoppedGate reports the node not ready with reason "grpc server stopped" once the gRPC
// server stopped serving on an error while the node runs. Its zero value is ready.
type grpcStoppedGate struct{ failed atomic.Bool }

func (g *grpcStoppedGate) fail() { g.failed.Store(true) }

func (g *grpcStoppedGate) NotReady() (string, bool) { return "grpc server stopped", g.failed.Load() }

// certExpiryReporter is implemented by listeners that report the expiry of the TLS
// certificate they serve; both default listeners do.
type certExpiryReporter interface {
	ReportCertExpiry(g metrics.Gauge)
}

// reportCertExpiry registers fsc_tls_cert_not_after and points it at the certificate of each
// listener serving one, labelled grpc, web and, when the operations endpoints have a listener
// of their own, metrics. A listener without TLS reports nothing, and a replaced one that does
// not implement ReportCertExpiry is skipped. A nil grpcServer or ownOps is skipped too,
// and so is everything when p is nil.
func reportCertExpiry(p metrics.Provider, grpcServer, webServer, ownOps any) {
	if p == nil {
		return
	}
	gauge := p.NewGauge(metrics.GaugeOpts{
		Namespace:  "fsc",
		Subsystem:  "tls",
		Name:       "cert_not_after",
		Help:       "Expiry of the TLS certificate a listener serves, in Unix seconds.",
		LabelNames: []string{"listener"},
	})
	for listener, s := range map[string]any{"grpc": grpcServer, "web": webServer, "metrics": ownOps} {
		if r, ok := s.(certExpiryReporter); ok {
			r.ReportCertExpiry(gauge.With("listener", listener))
		}
	}
}

// PolicyCheckerEntry provides a viewservice.PolicyChecker into PolicyCheckersGroup, the extension point for restricting the remote view API, such as
// which views each client may call. A module provides one during Install; the modules composed
// into one SDK share one container, so every entry is reached. None is provided by default.
//
// The view service accepts a command, unary or streamed, only if server.AccessControlChecker and
// then every checker in the group accept it, so a checker sees only authenticated callers. dig
// does not preserve the order of a group: checkers must not depend on each other's order. Check
// receives every command type and may be called concurrently; a refusal wraps view.ErrDenied.
// Decorating the viewservice.PolicyChecker binding replaces the whole composite, the built-in check
// included. See docs/platform/view/services/view-service.md, "Remote View API Access Control".
type PolicyCheckerEntry struct {
	dig.Out
	// Checker is the policy checker to add to the group; it must not be nil.
	Checker viewservice.PolicyChecker `group:"fsc-view-policy-checkers"`
}

// ReadinessGateEntry provides a web.ReadinessGate into ReadinessGatesGroup,
// the extension point for an application's own readiness. A module provides one during Install;
// the modules composed into one SDK share one container, so every entry is reached. None is provided by
// default.
//
// GET /readyz answers 503 with the reason of the first gate that is not ready, after the drain
// and migration gates and before connection state; an entry whose Gate is nil is skipped. dig does not preserve
// the order of a group, so gates must not depend on each other's order. NotReady runs on every
// probe, may be called concurrently and must not block. /healthz and the gRPC health service
// ignore the group.
type ReadinessGateEntry struct {
	dig.Out
	// Gate is the readiness gate to add to the group; a nil Gate is skipped.
	Gate web.ReadinessGate `group:"fsc-readiness-gates"`
}

// policyCheckers accepts a command only if every checker in it does. It runs them in slice
// order and returns the first error without running the rest.
type policyCheckers []viewservice.PolicyChecker

func (cs policyCheckers) Check(ctx context.Context, sc *viewservicepb.SignedCommand, c *viewservicepb.Command) error {
	for _, checker := range cs {
		if err := checker.Check(ctx, sc, c); err != nil {
			return err
		}
	}
	return nil
}

// newPolicyChecker returns the view service's viewservice.PolicyChecker: the access control
// checker, then every checker in PolicyCheckersGroup.
func newPolicyChecker(in struct {
	dig.In
	AccessControl *server.AccessControlChecker
	Checkers      []viewservice.PolicyChecker `group:"fsc-view-policy-checkers"`
},
) viewservice.PolicyChecker {
	return append(policyCheckers{in.AccessControl}, in.Checkers...)
}

// newViewServiceServer constructs the view service for the DI container. Commands are bound
// to the verified client TLS certificate of the connection they arrive on
// (server.BindToVerifiedClientCert). The command time window is fsc.view.remote.timeWindow,
// fsc.view.remote.maxMessageSize, when set, bounds commands and stream frames on every backend,
// and fsc.view.remote.maxConcurrentRequests, when positive, the commands running at once
// across every backend (see server.LoadRemoteConfig).
func newViewServiceServer(
	remote server.RemoteConfig,
	marshaller server.Marshaller,
	policyChecker viewservice.PolicyChecker,
	m *server.Metrics,
	tracerProvider tracing.Provider,
) (server.Service, error) {
	return server.NewServer(marshaller, policyChecker, m, tracerProvider, server.BindToVerifiedClientCert, remote.TimeWindow,
		server.WithMaxMessageSize(remote.MaxMessageSize), server.WithMaxConcurrentRequests(remote.MaxConcurrentRequests))
}
