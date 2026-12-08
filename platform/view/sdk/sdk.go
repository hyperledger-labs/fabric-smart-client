/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the view platform's SDK and the wiring the other platform SDKs build on.
// [SDK] installs the view services in a dig container and registers the services dig
// resolves with the FSC service registry. [NewBase], [Wrap] and [Compose] build a
// [driver.SDK] from modules, and [Register] and [Identity] help a module register its
// services.
package sdk

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	digendpoint "github.com/hyperledger-labs/fabric-smart-client/internal/view/sdk/dig/support/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/events/simple"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/id/kms/driver/file"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/auditinfo"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/binding"
	viewsql "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/driver/sql"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/signerinfo"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view/p2p"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/operations"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	viewgrpcserver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view/grpc/server"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

var logger = logging.MustGetLogger()

// A binary that links the view module reports its stores, as `version --json` does, without
// installing any SDK.
func init() { migrate.RegisterSchemas("view", viewsql.Schemas) }

// SDK is the view platform's SDK: the view Module on top of the SDK it is built from.
type SDK struct {
	driver.SDK
}

// NewSDK returns the view SDK of a node whose registry is registry.
func NewSDK(registry driver.Registry) *SDK {
	return &SDK{SDK: Compose(registry, &Module{})}
}

// NewFrom returns the view SDK on top of parent, usually NewBase.
func NewFrom(parent driver.SDK) *SDK {
	return &SDK{SDK: Wrap(parent, &Module{})}
}

// Module installs and runs the view platform: the view manager, P2P and comm services, the
// web, gRPC and operations servers, and the KVS. Its Stop stops the servers, then the comm
// service, then the KVS, then the tracer provider. Node.Stop drains it through the view
// manager, which it finds in the registry as a driver.Drainer, before any module stops, so
// that running views can finish.
type Module struct {
	// stop stops what Start started; nil before Start succeeded.
	stop func()
}

var (
	_ driver.Initializer = (*Module)(nil)
	_ driver.Starter     = (*Module)(nil)
	_ driver.PostStarter = (*Module)(nil)
	_ driver.Stopper     = (*Module)(nil)
)

// Install provides the view platform's constructors.
func (*Module) Install(c *dig.Container, _ driver.ConfigService) error {
	err := errors.Join(
		c.Provide(
			Identity[*config.Provider](),
			dig.As(new(id.ConfigProvider), new(digendpoint.ConfigService), new(dbdriver.Config), new(p2p.ConfigService)),
		),

		// Events
		c.Provide(simple.NewEventBus, dig.As(new(driver.EventSystem), new(driver.Publisher), new(driver.Subscriber))),

		// Storage service
		c.Provide(postgres.NewDbProviderWithMetrics),
		c.Provide(postgres.NewNamedDriver, dig.Group("db-drivers")),
		c.Provide(sqlite.NewDbProvider),
		c.Provide(sqlite.NewNamedDriver, dig.Group("db-drivers")),
		c.Provide(mem.NewNamedDriver, dig.Group("db-drivers")),
		c.Provide(newMultiplexedDriver),
		c.Provide(kvs.NewFromConfig),
		c.Provide(binding.NewDefaultStore),
		c.Provide(signerinfo.NewDefaultStore),
		c.Provide(auditinfo.NewDefaultStore),
		c.Provide(func() StoreOpenerEntry { return newViewStoreOpener(c) }),

		// Endpoint Service
		c.Provide(endpoint.NewService),
		c.Provide(
			Identity[*endpoint.Service](),
			dig.As(new(comm.EndpointService), new(id.EndpointService), new(digendpoint.Backend), new(view.EndpointService), new(p2p.EndpointService)),
		),
		c.Provide(digendpoint.NewResolversLoader),

		// Identity Service
		c.Provide(id.NewProvider),
		c.Provide(newKMSDriver),
		c.Provide(file.NewDriver, dig.Group("kms-drivers")),
		c.Provide(
			Identity[*id.Provider](),
			dig.As(new(digendpoint.IdentityService), new(viewgrpcserver.IdentityProvider), new(view.IdentityProvider), new(p2p.IdentityProvider)),
		),

		// View Manager
		c.Provide(view.NewRegistry),
		c.Provide(view.NewMetrics),
		c.Provide(view.NewContextFactory),
		c.Provide(view.NewManager),
		c.Provide(view.NewDefaultRunner),
		c.Provide(
			Identity[*view.Manager](),
			dig.As(new(viewgrpcserver.ViewManager), new(p2p.ViewManager), new(drainState), new(p2p.DrainState)),
		),
		c.Provide(p2p.NewDefaultRunner),
		// A closure, because dig does not fill variadic parameters such as NewService's options.
		c.Provide(func(
			viewManager p2p.ViewManager,
			identityProvider p2p.IdentityProvider,
			commLayer p2p.CommLayer,
			endpointService p2p.EndpointService,
			runner p2p.Runner,
			configService p2p.ConfigService,
			metricsProvider metrics.Provider,
			drain p2p.DrainState,
			rejections *security.Rejections,
		) *p2p.Service {
			return p2p.NewService(viewManager, identityProvider, commLayer, endpointService, runner, configService, p2p.WithMetrics(metricsProvider), p2p.WithDrainState(drain), p2p.WithRejections(rejections))
		}),

		// Comm service
		c.Provide(websocketHost),
		c.Provide(newHostProvider),
		c.Provide(func(
			hostProvider host.GeneratorProvider,
			endpointService *endpoint.Service,
			configService driver.ConfigService,
			metricsProvider metrics.Provider,
		) (*comm.Service, error) {
			return comm.NewService(hostProvider, endpointService, configService, metricsProvider)
		}),
		c.Provide(Identity[*comm.Service](), dig.As(new(p2p.CommLayer), new(view.SessionFactory))),

		// Sig Service
		c.Provide(sig.NewDeserializer),
		c.Provide(sig.NewService),
		c.Provide(
			Identity[*sig.Service](),
			dig.As(new(view.LocalIdentityChecker), new(viewgrpcserver.VerifierProvider), new(viewgrpcserver.SignerProvider), new(id.SigService)),
		),

		// Tracing
		c.Provide(func(o *operations.Options) operations.OperationsLogger {
			return operations.NewOperationsLogger(o.Logger)
		}),
		c.Provide(Identity[operations.OperationsLogger](), dig.As(new(operations.Logger))),
		c.Provide(operations.NewOptionsFromConfig),
		c.Provide(operations.NewOperationSystem),
		c.Provide(newTracerProvider),
		// Metrics
		c.Provide(func(o *operations.Options) metrics.Provider {
			return operations.NewMetricsProvider(o.Metrics)
		}),
		c.Provide(viewgrpcserver.NewMetrics),
		c.Provide(connstate.NewMetrics),
		c.Provide(security.NewRejections),

		// Listeners. A developer replaces one by decorating its constructor; the SDK calls the
		// constructor only when the listener is enabled.
		c.Provide(func() WebServerConstructor { return newWebServer }),
		c.Provide(func() GRPCServerConstructor { return newGRPCServer }),
		c.Provide(enabledWebServer),
		c.Provide(enabledGRPCServer),
		c.Provide(newOperationsServer),
		// The operations endpoints are served on their own listener when fsc.metrics.address
		// is set, and on the web listener otherwise.
		c.Provide(func(ops operationsServer) operations.Server { return ops }, dig.As(new(operations.Server))),

		// GRPC server
		c.Provide(viewgrpcserver.NewResponseMarshaler, dig.As(new(viewgrpcserver.Marshaller))),
		c.Provide(viewgrpcserver.NewAccessControlChecker),
		c.Provide(newPolicyChecker),
		c.Provide(viewgrpcserver.LoadRemoteConfig),
		c.Provide(newViewServiceServer, dig.As(new(viewgrpcserver.Service))),
		// Transports of the remote view API, mounted by Start as fsc.view.remote.backends lists.
		c.Provide(newGRPCBackend, dig.Group(BackendsGroup)),
		c.Provide(newWebBackend, dig.Group(BackendsGroup)),
	)
	return err
}

// Init checks the listener configuration and registers the view services in the registry.
func (*Module) Init(c *dig.Container) error {
	// Check the listener configuration before Start constructs the servers: newGRPCServer
	// binds its listener during construction, and a configuration that does not mean what
	// it says must fail with nothing listening, with the check's own error rather than a
	// dependency-injection chain around it.
	if err := c.Invoke(CheckTLSConfig); err != nil {
		return err
	}
	if err := c.Invoke(checkHostProvider); err != nil {
		return err
	}

	// Register services in driver.Registry
	err := errors.Join(
		c.Invoke(registerStoreOpeners),
		Register[*comm.Service](c),
		Register[*config.Provider](c),
		Register[*endpoint.Service](c),
		Register[*id.Provider](c),
		Register[*kvs.KVS](c),
		Register[*security.Rejections](c),
		Register[*sig.Service](c),
		Register[tracing.Provider](c),
		Register[*view.Manager](c),
		Register[*view.Registry](c),
	)
	if err != nil {
		return err
	}

	// Bind and BindProven report refused and conflicting bindings to the node's rejections counter.
	if err := c.Invoke(func(s *endpoint.Service, rj *security.Rejections) { s.SetRejections(rj) }); err != nil {
		return err
	}

	// Load endpoint service's resolvers
	if err := c.Invoke(func(resolverService *digendpoint.ResolversLoader) error { return resolverService.LoadResolvers() }); err != nil {
		return err
	}
	return nil
}

// Start starts the comm service, the P2P service and the servers.
func (m *Module) Start(ctx context.Context, c *dig.Container) error {
	return c.Invoke(func(in struct {
		dig.In
		GRPCServer       GRPCServer
		ViewManager      viewgrpcserver.ViewManager
		P2PService       *p2p.Service
		ViewService      viewgrpcserver.Service
		CommService      *comm.Service
		WebServer        WebServer
		OperationsServer operationsServer
		System           *operations.System
		KVS              *kvs.KVS
		ConfigService    driver.ConfigService
		Remote           viewgrpcserver.RemoteConfig
		ConnStates       *connstate.Metrics
		MetricsProvider  metrics.Provider     `optional:"true"`
		Backends         []Backend            `group:"view-remote-backends"`
		Drain            drainState           `optional:"true"`
		ReadinessGates   []web.ReadinessGate  `group:"fsc-readiness-gates"`
		Tracer           trace.TracerProvider `name:"base-tracer-provider" optional:"true"`
	},
	) (err error) {
		// A failure releases what a node that never serves would otherwise keep: the gRPC
		// listener, bound when it was built, the P2P host (below) and the KVS.
		defer func() {
			if err == nil {
				return
			}
			if in.GRPCServer != nil {
				in.GRPCServer.Stop()
			}
			if in.KVS != nil {
				in.KVS.Stop()
			}
		}()
		viewService := in.ViewService
		grpcGate := &grpcStoppedGate{}
		var drain web.ReadinessGate
		if in.Drain != nil {
			gate := drainGate{Service: in.ViewService, state: in.Drain}
			viewService, drain = gate, gate
			if hs, ok := in.GRPCServer.(interface{ SetNotServing() }); ok {
				in.Drain.OnDrain(hs.SetNotServing)
			}
		}
		viewgrpcserver.InstallViewHandler(in.ViewManager, in.ViewService, viewgrpcserver.RemoteViewTimeout(in.ConfigService))
		mountHealth(in.WebServer, in.ConnStates, drain, append([]web.ReadinessGate{grpcGate}, in.ReadinessGates...)...)
		reportCertExpiry(in.MetricsProvider, in.GRPCServer, in.WebServer, in.OperationsServer.Own)
		if err := mountBackends(in.Remote, in.Backends, viewService); err != nil {
			return err
		}
		// Comm outlives the node context: Stop stops it after the servers, so that responders
		// cancelled with the node context can still send their replies.
		commCtx, stopComm := context.WithCancel(context.WithoutCancel(ctx))
		in.CommService.Start(commCtx)
		defer func() { //nolint:contextcheck // Stop takes no context; commCtx is cancelled first
			if err != nil {
				// The P2P service's start binds the host; cancelling commCtx alone does not
				// close it when the cancel wins the race to the comm service's start.
				stopComm()
				in.CommService.Stop()
			}
		}()

		if err := in.P2PService.Start(ctx); err != nil {
			return err
		}

		stopServers, err := startServe(in.GRPCServer, in.WebServer, in.OperationsServer, in.System, grpcGate)
		if err != nil {
			return err
		}
		m.stop = func() { //nolint:contextcheck // Stop runs after the node context is cancelled, so it has none to pass
			stopServers()
			logger.Info("comm service stopping...")
			stopComm()
			in.CommService.Stop()
			if in.KVS != nil {
				logger.Info("kvs stopping...")
				in.KVS.Stop()
			}
			shutdownTracer(in.Tracer)
		}

		return nil
	})
}

// Stop stops the web, metrics, gRPC and operations servers, waiting within a bound for their
// in-flight handlers, then the comm service, then the KVS, then shuts the tracer provider
// down, exporting the spans it still holds within tracerShutdownTimeout. The node context
// passed to Start is cancelled by then, so view-API calls and responders still running have
// been cancelled. It does nothing for a module that has not started.
func (m *Module) Stop() error {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	return nil
}

// tracerShutdownTimeout bounds how long Stop waits for the tracer provider to export the
// spans it still holds.
const tracerShutdownTimeout = 5 * time.Second

// shutdownTracer shuts tp down, if it can be, so the spans it still buffers are exported.
func shutdownTracer(tp trace.TracerProvider) {
	s, ok := tp.(interface{ Shutdown(context.Context) error })
	if !ok {
		return
	}
	logger.Info("tracer provider stopping...")
	ctx, cancel := context.WithTimeout(context.Background(), tracerShutdownTimeout)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		logger.Warnf("failed shutting down the tracer provider: %v", err)
	}
}

// PostStart logs the installed services at debug level.
func (*Module) PostStart(_ context.Context, c *dig.Container) error {
	if logger.IsEnabledFor(logging.DebugLevel) {
		logger.Debugf("Services installed:\n%s", visualize(c))
	}
	return nil
}
