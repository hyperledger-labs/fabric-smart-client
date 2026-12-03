/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	commondig "github.com/hyperledger-labs/fabric-smart-client/platform/common/sdk/dig"
	digutils "github.com/hyperledger-labs/fabric-smart-client/platform/common/utils/dig"
	digendpoint "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig/support/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/provider"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/events"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/events/simple"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver/file"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/operations"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/auditinfo"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/binding"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/memory"
	viewsql "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/signerinfo"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	viewgrpcserver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view/grpc/server"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view/p2p"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

var logger = logging.MustGetLogger()

// SDK installs and runs the view platform: the view manager, P2P and comm services, the web,
// gRPC and operations servers, and the KVS. Its Stop stops the servers, then the comm service,
// then the KVS, then the tracer provider. Node.Stop drains it through the view manager, which
// it finds in the registry as a node.Drainer, before any SDK stops, so that running views can
// finish; SDKs that wrap this one need not pass the drain through.
type SDK struct {
	commondig.SDK

	// stop stops what Start started; nil before Start succeeded.
	stop func()
}

// NewSDKFromContainer returns a view SDK that provides its services into c and reads its
// configuration from the config.Provider in registry.
func NewSDKFromContainer(c *dig.Container, registry services.Registry) *SDK {
	configService := config.GetProvider(registry)
	return NewSDKFrom(commondig.NewBaseSDK(c, configService), registry)
}

func NewSDK(registry services.Registry) *SDK {
	return NewSDKFromContainer(dig.New(), registry)
}

func NewSDKFrom(baseSDK commondig.SDK, registry services.Registry) *SDK {
	migrate.RegisterSchemas("view", viewsql.Schemas)
	sdk := &SDK{SDK: baseSDK}
	err := errors.Join(
		sdk.Container().Provide(func() services.Registry { return registry }),
		sdk.Container().Provide(
			digutils.Identity[services.Registry](),
			dig.As(new(services.Provider), new(services.Registry)),
		),
		sdk.Container().Provide(func() *config.Provider { return config.GetProvider(registry) }),
		sdk.Container().Provide(
			digutils.Identity[*config.Provider](),
			dig.As(new(driver.ConfigService), new(id.ConfigProvider), new(digendpoint.ConfigService), new(dbdriver.Config), new(p2p.ConfigService)),
		),
	)
	if err != nil {
		panic(err)
	}
	return sdk
}

func (p *SDK) Install() error {
	// Check the listener configuration before Start constructs the servers: NewGRPCServer
	// binds its listener during construction, and a configuration that does not mean what
	// it says must fail with nothing listening, with the check's own error rather than a
	// dependency-injection chain around it.
	if err := p.Container().Invoke(CheckTLSConfig); err != nil {
		return err
	}

	err := errors.Join(
		// Events
		p.Container().Provide(simple.NewEventBus, dig.As(new(events.EventSystem), new(events.Publisher), new(events.Subscriber))),

		// Storage service
		p.Container().Provide(postgres.NewDbProviderWithMetrics),
		p.Container().Provide(postgres.NewNamedDriver, dig.Group("db-drivers")),
		p.Container().Provide(sqlite.NewDbProvider),
		p.Container().Provide(sqlite.NewNamedDriver, dig.Group("db-drivers")),
		p.Container().Provide(mem.NewNamedDriver, dig.Group("db-drivers")),
		p.Container().Provide(newMultiplexedDriver),
		p.Container().Provide(newKVS),
		p.Container().Provide(binding.NewDefaultStore),
		p.Container().Provide(signerinfo.NewDefaultStore),
		p.Container().Provide(auditinfo.NewDefaultStore),
		p.Container().Provide(func() StoreOpenerEntry { return newViewStoreOpener(p.Container()) }),

		// Endpoint Service
		p.Container().Provide(endpoint.NewService),
		p.Container().Provide(
			digutils.Identity[*endpoint.Service](),
			dig.As(new(comm.EndpointService), new(id.EndpointService), new(digendpoint.Backend), new(view.EndpointService), new(p2p.EndpointService)),
		),
		p.Container().Provide(digendpoint.NewResolversLoader),

		// Identity Service
		p.Container().Provide(id.NewProvider),
		p.Container().Provide(newKMSDriver),
		p.Container().Provide(file.NewDriver, dig.Group("kms-drivers")),
		p.Container().Provide(
			digutils.Identity[*id.Provider](),
			dig.As(new(digendpoint.IdentityService), new(viewgrpcserver.IdentityProvider), new(view.IdentityProvider), new(p2p.IdentityProvider)),
		),

		// View Manager
		p.Container().Provide(view.NewRegistry),
		p.Container().Provide(view.NewMetrics),
		p.Container().Provide(view.NewContextFactory),
		p.Container().Provide(view.NewManager),
		p.Container().Provide(view.NewDefaultRunner),
		p.Container().Provide(
			digutils.Identity[*view.Manager](),
			dig.As(new(viewgrpcserver.ViewManager), new(p2p.ViewManager), new(drainState), new(p2p.DrainState)),
		),
		p.Container().Provide(p2p.NewDefaultRunner),
		// A closure, because dig does not fill variadic parameters such as NewService's options.
		p.Container().Provide(func(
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
		p.Container().Provide(provider.NewHostProvider),
		p.Container().Provide(func(
			hostProvider host.GeneratorProvider,
			endpointService *endpoint.Service,
			configService driver.ConfigService,
			metricsProvider metrics.Provider,
		) (*comm.Service, error) {
			return comm.NewService(hostProvider, endpointService, configService, metricsProvider)
		}),
		p.Container().Provide(digutils.Identity[*comm.Service](), dig.As(new(p2p.CommLayer), new(view.SessionFactory))),

		// Sig Service
		p.Container().Provide(sig.NewDeserializer),
		p.Container().Provide(sig.NewService),
		p.Container().Provide(
			digutils.Identity[*sig.Service](),
			dig.As(new(view.LocalIdentityChecker), new(viewgrpcserver.VerifierProvider), new(viewgrpcserver.SignerProvider), new(id.SigService)),
		),

		// Tracing
		p.Container().Provide(NewOperationsLogger),
		p.Container().Provide(digutils.Identity[operations.OperationsLogger](), dig.As(new(operations.Logger))),
		p.Container().Provide(NewOperationsOptions),
		p.Container().Provide(operations.NewOperationSystem),
		p.Container().Provide(newTracerProvider),
		// Metrics
		p.Container().Provide(func(o *operations.Options) metrics.Provider {
			return operations.NewMetricsProvider(o.Metrics)
		}),
		p.Container().Provide(viewgrpcserver.NewMetrics),
		p.Container().Provide(connstate.NewMetrics),
		p.Container().Provide(security.NewRejections),

		// Listeners. A developer replaces one by decorating its constructor; the SDK calls the
		// constructor only when the listener is enabled.
		p.Container().Provide(func() WebServerConstructor { return NewWebServer }),
		p.Container().Provide(func() GRPCServerConstructor { return NewGRPCServer }),
		p.Container().Provide(enabledWebServer),
		p.Container().Provide(enabledGRPCServer),
		p.Container().Provide(NewOperationsServer),
		// The operations endpoints are served on their own listener when fsc.metrics.address
		// is set, and on the web listener otherwise.
		p.Container().Provide(func(ops OperationsServer) operations.Server { return ops }, dig.As(new(operations.Server))),

		// GRPC server
		p.Container().Provide(viewgrpcserver.NewResponseMarshaler, dig.As(new(viewgrpcserver.Marshaller))),
		p.Container().Provide(viewgrpcserver.NewAccessControlChecker),
		p.Container().Provide(newPolicyChecker),
		p.Container().Provide(LoadRemoteConfig),
		p.Container().Provide(NewViewServiceServer, dig.As(new(viewgrpcserver.Service))),
		// Transports of the remote view API, mounted by Start as fsc.view.remote.backends lists.
		p.Container().Provide(newGRPCBackend, dig.Group(BackendsGroup)),
		p.Container().Provide(newWebBackend, dig.Group(BackendsGroup)),
	)
	if err != nil {
		return err
	}

	// Call the parent
	if err := p.SDK.Install(); err != nil {
		return err
	}

	// Register services in services.Registry
	err = errors.Join(
		p.Container().Invoke(func(r services.Registry) error { return r.RegisterService(storeOpeners{c: p.Container()}) }),
		digutils.Register[*comm.Service](p.Container()),
		digutils.Register[*config.Provider](p.Container()),
		digutils.Register[*endpoint.Service](p.Container()),
		digutils.Register[*id.Provider](p.Container()),
		digutils.Register[*kvs.KVS](p.Container()),
		digutils.Register[*security.Rejections](p.Container()),
		digutils.Register[*sig.Service](p.Container()),
		digutils.Register[tracing.Provider](p.Container()),
		digutils.Register[*view.Manager](p.Container()),
		digutils.Register[*view.Registry](p.Container()),
	)
	if err != nil {
		return err
	}

	// Bind and BindProven report refused and conflicting bindings to the node's rejections counter.
	if err := p.Container().Invoke(func(s *endpoint.Service, rj *security.Rejections) { s.SetRejections(rj) }); err != nil {
		return err
	}

	// Load endpoint service's resolvers
	if err := p.Container().Invoke(func(resolverService *digendpoint.ResolversLoader) error { return resolverService.LoadResolvers() }); err != nil {
		return err
	}
	return nil
}

func (p *SDK) Start(ctx context.Context) error {
	if err := p.SDK.Start(ctx); err != nil {
		return err
	}
	return p.Container().Invoke(func(in struct {
		dig.In
		GRPCServer       GRPCServer
		ViewManager      viewgrpcserver.ViewManager
		P2PService       *p2p.Service
		ViewService      viewgrpcserver.Service
		CommService      *comm.Service
		WebServer        WebServer
		OperationsServer OperationsServer
		System           *operations.System
		KVS              *kvs.KVS
		ConfigService    driver.ConfigService
		Remote           RemoteConfig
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
		viewgrpcserver.InstallViewHandler(in.ViewManager, in.ViewService, RemoteViewTimeout(in.ConfigService))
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
		p.stop = func() { //nolint:contextcheck // Stop runs after the node context is cancelled, so it has none to pass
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
// down, exporting the spans it still holds within tracerShutdownTimeout, and then the SDK it
// wraps. The node context passed to Start is cancelled by then, so view-API calls and
// responders still running have been cancelled. It does nothing for an SDK that has not started.
func (p *SDK) Stop() error {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	return p.SDK.Stop()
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

func (p *SDK) PostStart(ctx context.Context) error {
	if logger.IsEnabledFor(logging.DebugLevel) {
		logger.Debugf("Services installed:\n%s", digutils.Visualize(p.Container()))
	}
	return p.SDK.PostStart(ctx)
}
