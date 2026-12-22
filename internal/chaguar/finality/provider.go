/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package finality

import (
	"context"

	"github.com/Chaguar/common/api/committerpb"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/deferred"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	finalityapi "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

// ComponentChaguarNotification is the component label of the connection-state metrics for connections to the Chaguar notification service.
const ComponentChaguarNotification = "chaguar_notification"

// GRPCClientProvider provides gRPC client connections for a given network.
type GRPCClientProvider interface {
	// NotificationServiceClient returns a gRPC client connection for the specified network.
	// skip is a connection it returned before, or nil. It returns the first connection,
	// in configuration order, that is neither skip nor failing; when every connection is
	// skip or failing, it returns the first one, which can be skip.
	NotificationServiceClient(network string, skip *grpc.ClientConn) (*grpc.ClientConn, error)
}

// ServiceConfigProvider provides gRPC configuration for a given network.
type ServiceConfigProvider interface {
	// NotificationServiceConfig returns the configuration for the notification service for the specified network.
	NotificationServiceConfig(network string) (*config.Config, error)
}

// NewProvider creates a new instance of the Provider, which implements finality.ManagerProvider.
// This provider manages the lifecycle of finality.Manager instances, one per network, each
// with its own notification stream. Each manager reports the state of its notification stream
// to connState under the chaguar_notification component, with an empty channel label; a nil
// connState reports nothing.
func NewProvider(grpcClientProvider GRPCClientProvider, configProvider ServiceConfigProvider, connState *connstate.Metrics) *Provider {
	p := &Provider{
		grpcClientProvider:     grpcClientProvider,
		configProvider:         configProvider,
		connState:              connState,
		newNotificationManager: newNotificationManagerWithGRPC,
		baseCtx:                deferred.NewHolder[context.Context]("finality listener manager provider base context"),
	}
	p.managers = lazy.NewProvider(p.newManager)
	return p
}

// Provider implements finality.ManagerProvider and manages finality.Manager instances.
//
// The root context for the listening goroutines is not available when the
// Provider is built; the SDK supplies it during startup, via Initialize. Until
// then Manager reports [driver.ErrNotInitialized].
type Provider struct {
	newNotificationManager func(network string, gcp GRPCClientProvider, cfg config.Config) (*notificationListenerManager, error)
	configProvider         ServiceConfigProvider
	grpcClientProvider     GRPCClientProvider
	connState              *connstate.Metrics
	managers               lazy.Provider[string, finalityapi.Manager]

	// baseCtx holds the root context of all Manager goroutines, installed by
	// Initialize. It is a deferred.Holder because Manager reads it without
	// calling Once.Do, so a sync.Once would not order the read after the write.
	baseCtx *deferred.Holder[context.Context]
}

// resolveConfig looks up the notification service config for network, falling
// back to config.DefaultConfig() when the Provider has no configProvider (as in
// unit tests that never reach a real network).
func (p *Provider) resolveConfig(network string) (config.Config, error) {
	if p.configProvider == nil {
		return config.DefaultConfig(), nil
	}
	cfg, err := p.configProvider.NotificationServiceConfig(network)
	if err != nil {
		return config.Config{}, errors.Wrapf(err, "get notification service config [network=%s]", network)
	}
	return *cfg, nil
}

// Initialize sets the base context for the provider, the parent of the listening
// goroutines of each Manager. Only the first non-nil context is kept.
//
// A nil context is ignored: installing one would leave the provider looking
// initialized while every listener goroutine ran on nil, which surfaces as a
// panic inside gRPC with nothing pointing back here. The provider stays
// uninitialized instead, so Manager keeps reporting it.
//
// IMPORTANT: This method MUST be called during service setup before calling Manager.
func (p *Provider) Initialize(ctx context.Context) {
	if ctx == nil {
		logger.Error("Finality Provider.Initialize called with a nil context, ignoring it")
		return
	}

	// The error is discarded because the update function cannot fail; keeping
	// the first context is expressed by returning it unchanged.
	_ = p.baseCtx.Update(func(current context.Context, loaded bool) (context.Context, error) {
		if loaded {
			return current, nil
		}
		logger.Debug("Provider initialized with base context")
		return ctx, nil
	})
}

// Manager returns the Manager of network, built on the first call and shared afterwards.
// A new manager is served in the background until the base context ends, reconnecting
// its notification stream whenever it fails; see notificationListenerManager.run.
func (p *Provider) Manager(network string) (finalityapi.Manager, error) {
	return p.managers.Get(network)
}

func (p *Provider) newManager(network string) (finalityapi.Manager, error) {
	// Read once, so that the manager built here and the context its goroutine
	// runs on come from the same read.
	baseCtx, err := p.baseCtx.Get()
	if err != nil {
		return nil, err
	}
	cfg, err := p.resolveConfig(network)
	if err != nil {
		return nil, err
	}
	lm, err := p.newNotificationManager(network, p.grpcClientProvider, cfg)
	if err != nil {
		return nil, err
	}
	lm.newConn = func(endpoint string) *connstate.Tracker {
		return p.connState.Tracker(connstate.Labels{Network: network, Component: ComponentChaguarNotification, Endpoint: endpoint})
	}

	// run reconnects the notification stream itself and returns only once
	// baseCtx ends, so the manager stays cached, and usable by the channels
	// that hold it, across stream failures.
	go func() {
		logger.Debugf("Starting notification listener manager for network %s", network)
		if err := lm.run(baseCtx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Errorf("Notification listener manager stopped unexpectedly for network %s: %s", network, err)
		}
		p.managers.Delete(network)
		logger.Debugf("manager removed for network %s", network)
	}()
	logger.Debugf("manager is created and listening for network %s", network)
	return lm, nil
}

// newNotificationManagerWithGRPC creates and initializes a notificationListenerManager using the GRPCClientProvider.
//
// cfg is expected to already be fully resolved (see config.NewNotificationServiceConfig /
// config.DefaultConfig). The pool sizes are clamped anyway: they reach make() and the
// worker loop directly, where zero leaves nothing to drain the queue and negative panics.
func newNotificationManagerWithGRPC(network string, grpcClientProvider GRPCClientProvider, cfg config.Config) (*notificationListenerManager, error) {
	newNotifyClient := func() (committerpb.SidecarServiceClient, string, error) {
		cc, err := grpcClientProvider.NotificationServiceClient(network, nil)
		if err != nil {
			return nil, "", errors.Wrapf(err, "get grpc client for notification service [network=%s]", network)
		}
		// Create the gRPC client stub for the committer sidecar service
		return committerpb.NewSidecarServiceClient(cc), cc.Target(), nil
	}

	// Fail now on a broken configuration: run retries a failing newNotifyClient forever,
	// where the error would only ever surface as reconnect warnings.
	if _, _, err := newNotifyClient(); err != nil {
		return nil, err
	}

	nlm := &notificationListenerManager{
		newNotifyClient:  newNotifyClient,
		requestQueue:     make(chan *committerpb.NotificationRequest),  // Queue for outgoing requests to the committer
		responseQueue:    make(chan *committerpb.NotificationResponse), // Queue for incoming responses/notifications
		handlers:         make(map[driver.TxID]*handlerEntry),          // Map: txID -> listeners + local expiry deadline
		handlerWorkers:   max(cfg.HandlerWorkers, 1),
		handlerQueueSize: max(cfg.HandlerQueueSize, 1),
		handlerTimeout:   cfg.HandlerTimeout,
		requestTimeout:   cfg.RequestTimeout,
		listenerTTL:      cfg.ListenerTTL,
		sweepInterval:    cfg.SweepInterval,
	}

	return nlm, nil
}
