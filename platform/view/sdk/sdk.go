/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sdk is the view platform's SDK and the wiring the other platform SDKs build on.
// [Module] installs the view services in a dig container and registers the services dig
// resolves with the FSC service registry. [Compose] builds a node's [driver.SDK] from
// modules, the view Module first; [Wrap] puts a module on top of an SDK built elsewhere.
// [Register] and [Identity] help a module register its services.
package sdk

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm"
	iendpoint "github.com/hyperledger-labs/fabric-smart-client/internal/view/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/events/simple"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/kms/file"
	kmspkcs11 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/kms/pkcs11"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/sigconfig"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/schema"
	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	viewgrpcserver "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/grpc/server"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/p2p"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/operations"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

var logger = logging.MustGetLogger()

// A binary that links the view module reports its stores, as `version --json` does, without
// installing any SDK.
func init() { migrate.RegisterSchemas("view", schema.Schemas) }

// Module installs and runs the view platform: the view manager, P2P and comm services, the
// web, gRPC and operations servers, and the KVS. Its Stop stops the servers, then the comm
// service, then the KVS, then the tracer provider. Node.Stop drains it through the view
// manager, which it finds in the registry as a driver.Drainer, before any module stops, so
// that running views can finish.
type Module struct {
	// stop stops what Start started; nil before Start succeeded.
	stop func(ctx context.Context) error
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
			Identity[*config.Service](),
			dig.As(new(kmsdriver.Config), new(iendpoint.ConfigService), new(vstore.Config), new(p2p.ConfigService)),
		),

		// Events
		c.Provide(simple.NewEventBus, dig.As(new(driver.Publisher), new(driver.Subscriber))),

		// Storage service
		c.Provide(postgres.NewDBProviderWithMetrics),
		c.Provide(postgres.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(sqlite.NewDBProvider),
		c.Provide(sqlite.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(memory.NewNamedDriver, dig.Group(DBDriversGroup)),
		c.Provide(newMultiplexedDriver),
		c.Provide(func() StoreOpenerEntry { return newViewStoreOpener(c) }),

		// Endpoint Service
		c.Provide(endpoint.NewService),
		c.Provide(
			Identity[*endpoint.Service](),
			dig.As(new(comm.EndpointService), new(id.EndpointService), new(iendpoint.Backend), new(iviewservice.EndpointService), new(p2p.EndpointService)),
		),
		c.Provide(iendpoint.NewResolversLoader),

		// The identity service is provided by Init, which loads the default identity under its
		// context.
		c.Provide(newKMSDriver),
		c.Provide(file.NewDriver, dig.Group(KMSDriversGroup)),
		c.Provide(func(cs driver.ConfigService) kmsdriver.NamedDriver { return kmspkcs11.NewDriver(cs) }, dig.Group(KMSDriversGroup)),
		c.Provide(
			Identity[*id.Service](),
			dig.As(new(iendpoint.IdentityService), new(viewgrpcserver.IdentityProvider), new(iviewservice.IdentityProvider), new(p2p.IdentityProvider), new(viewservice.IdentityProvider)),
		),

		// View Manager
		c.Provide(viewservice.NewRegistry),
		c.Provide(Identity[*viewservice.Registry](), dig.As(new(iviewservice.Registry))),
		c.Provide(iviewservice.NewMetrics),
		c.Provide(iviewservice.NewContextFactory),
		c.Provide(iviewservice.NewManager),
		c.Provide(iviewservice.NewDefaultRunner),
		c.Provide(
			Identity[*iviewservice.Manager](),
			dig.As(new(viewservice.Manager), new(viewgrpcserver.ViewManager), new(p2p.ViewManager), new(drainState), new(p2p.DrainState)),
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
		c.Provide(newHostFactory),
		c.Provide(func(
			hostFactory commdriver.HostFactory,
			endpointService *endpoint.Service,
			configService driver.ConfigService,
			metricsProvider metrics.Provider,
		) (*comm.Service, error) {
			return comm.NewService(hostFactory, endpointService, configService, metricsProvider)
		}),
		c.Provide(Identity[*comm.Service](), dig.As(new(p2p.CommLayer), new(iviewservice.SessionFactory))),

		// Sig Service
		c.Provide(newSigDeserializer),
		c.Provide(newSigCacheSize),
		c.Provide(newSigService),
		c.Provide(
			Identity[*sig.Service](),
			dig.As(new(iviewservice.LocalIdentityChecker), new(viewgrpcserver.VerifierProvider), new(viewgrpcserver.SignerProvider), new(id.SigService)),
		),

		// Tracing
		c.Provide(func(o *operations.Options) operations.Logger {
			return operations.NewLogger(o.Logger)
		}),
		c.Provide(operations.NewOptionsFromConfig),
		c.Provide(operations.NewOperationSystem),
		// Metrics
		c.Provide(func(o *operations.Options) metrics.Provider {
			return operations.NewMetricsProvider(o.Metrics)
		}),
		c.Provide(viewgrpcserver.NewMetrics),
		c.Provide(connstate.NewMetrics),
		c.Provide(security.NewRejections),

		// Listeners. A test replaces one by decorating its constructor; the SDK calls the
		// constructor only when the listener is enabled.
		c.Provide(func() webServerConstructor { return newWebServer }),
		c.Provide(func() grpcServerConstructor { return newGRPCServer }),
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
		c.Provide(newGRPCBackend, dig.Group(backendsGroup)),
		c.Provide(newWebBackend, dig.Group(backendsGroup)),
	)
	return err
}

// Init checks the listener configuration, opens the view stores, builds the tracer providers
// and loads the node's identities under ctx, registers the view services in the registry and
// loads the endpoint resolvers under ctx.
func (*Module) Init(ctx context.Context, c *dig.Container) error {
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

	// Open the stores and build the tracer providers under ctx, before any service that
	// needs them, in this module or in a module that initializes or starts after it.
	if err := errors.Join(provideViewStores(ctx, c), provideTracerProviders(ctx, c)); err != nil {
		return err
	}

	// The identity service loads the default identity under ctx; the endpoint service it
	// needs reads the binding store provided above. Like a store, it is provided with the
	// error of building it, so that the store openers below are still registered and
	// node migrate --check reports every pending store.
	// The key of the default identity is provided too, for the host factory, without the
	// error: a failed load is reported once, by the identity service.
	var idService *id.Service
	var key identityKey
	idErr := c.Invoke(func(cfg kmsdriver.Config, sigService id.SigService, endpointService id.EndpointService, kms kmsdriver.Driver) (err error) {
		idService, err = id.NewService(ctx, cfg, sigService, endpointService, keyRecorder{Driver: kms, key: &key})
		return err
	})
	if err := errors.Join(provideOpened(c, idService, idErr), provideOpened(c, key, nil)); err != nil {
		return err
	}

	// Register services in driver.Registry
	err := errors.Join(
		c.Invoke(registerStoreOpeners),
		Register[*config.Service](c),
		Register[driver.ConfigService](c),
		Register[*endpoint.Service](c),
		Register[*id.Service](c),
		Register[*kvs.KVS](c),
		Register[metrics.Provider](c),
		Register[*security.Rejections](c),
		Register[*sig.Service](c),
		Register[tracing.Provider](c),
		Register[viewservice.IdentityProvider](c),
		Register[viewservice.Manager](c),
		Register[*viewservice.Registry](c),
	)
	if err != nil {
		return err
	}

	// Bind and BindProven report refused and conflicting bindings to the node's rejections counter.
	if err := c.Invoke(func(s *endpoint.Service, rj *security.Rejections) { s.SetRejections(rj) }); err != nil {
		return err
	}

	// Load endpoint service's resolvers
	if err := c.Invoke(func(resolverService *iendpoint.ResolversLoader) error { return resolverService.LoadResolvers(ctx) }); err != nil {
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
		Backends         []backend            `group:"view-remote-backends"`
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
				_ = in.GRPCServer.Stop(ctx) // the start error is the one to report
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
		defer func() {
			if err != nil {
				// The P2P service's start binds the host; cancelling commCtx alone does not
				// close it when the cancel wins the race to the comm service's start.
				stopComm()
				_ = in.CommService.Stop(ctx) // the start error is the one to report
			}
		}()

		if err := in.P2PService.Start(ctx); err != nil {
			return err
		}

		stopServers, err := startServe(ctx, in.GRPCServer, in.WebServer, in.OperationsServer, in.System, grpcGate)
		if err != nil {
			return err
		}
		m.stop = func(ctx context.Context) error {
			serversErr := stopServers(ctx)
			logger.Info("comm service stopping...")
			stopComm()
			commErr := errors.WithMessage(in.CommService.Stop(ctx), "failed stopping comm service")
			if in.KVS != nil {
				logger.Info("kvs stopping...")
				in.KVS.Stop()
			}
			shutdownTracer(ctx, in.Tracer)
			return errors.Join(serversErr, commErr)
		}

		return nil
	})
}

// Stop stops the web, metrics, gRPC and operations servers, waiting until ctx is done for
// their in-flight handlers, then the comm service, then the KVS, then shuts the tracer
// provider down, exporting the spans it still holds within tracerShutdownTimeout or until
// ctx is done. A done ctx skips the waits but not the steps: every listener is still closed.
// The node context passed to Start is cancelled by then, so view-API calls and responders
// still running have been cancelled. It returns the errors of the servers and the comm
// service, joined, such as those of a server whose handlers outlived ctx; every step runs
// either way. It does nothing for a module that has not started.
func (m *Module) Stop(ctx context.Context) error {
	if m.stop == nil {
		return nil
	}
	stop := m.stop
	m.stop = nil
	return stop(ctx)
}

// tracerShutdownTimeout bounds how long Stop waits for the tracer provider to export the
// spans it still holds.
const tracerShutdownTimeout = 5 * time.Second

// shutdownTracer shuts tp down, if it can be, so the spans it still buffers are exported.
func shutdownTracer(ctx context.Context, tp trace.TracerProvider) {
	s, ok := tp.(interface{ Shutdown(context.Context) error })
	if !ok {
		return
	}
	logger.Info("tracer provider stopping...")
	ctx, cancel := context.WithTimeout(ctx, tracerShutdownTimeout)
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

// newSigCacheSize reads fsc.sig.cache.size, which bounds the caches of every signature service
// of the node.
func newSigCacheSize(cs driver.ConfigService) (sigconfig.CacheSize, error) {
	return sigconfig.CacheSizeFromConfig(cs)
}

func newSigService(deserializer driver.SigDeserializer, auditInfoKVS vstore.AuditInfoStore, signerKVS vstore.SignerInfoStore, size sigconfig.CacheSize) *sig.Service {
	return sig.NewService(deserializer, auditInfoKVS, signerKVS, sig.WithCacheSize(int(size)))
}

// newSigDeserializer returns the node's signature deserializer with the x509 deserializer
// added. The other platforms' Init add theirs after it, so x509 is tried first.
func newSigDeserializer() driver.SigDeserializer {
	d := sig.NewMultiplexDeserializer()
	d.AddDeserializer(&x509.Deserializer{})
	return d
}
