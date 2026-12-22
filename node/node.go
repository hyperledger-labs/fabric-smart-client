/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"context"
	"encoding/json"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

var logger = logging.MustGetLogger()

const (
	// drainTimeoutKey bounds how long Node.Stop waits for running views to finish.
	drainTimeoutKey = "fsc.shutdown.drainTimeout"
	// teardownTimeoutKey bounds how long Node.Stop waits for the SDKs to stop.
	teardownTimeoutKey = "fsc.shutdown.teardownTimeout"
	// defaultShutdownTimeout applies to both keys when they are unset or negative.
	defaultShutdownTimeout = 30 * time.Second
)

// configService is the configuration Node.Stop reads its timeouts from, and
// Node.Migrate overrides skipCreateTable in.
type configService interface {
	IsSet(key string) bool
	GetDuration(key string) time.Duration
	RawSubtree(key string) (map[string]any, bool)
	MergeConfig(raw []byte) error
}

// drainTimeout returns fsc.shutdown.drainTimeout: defaultShutdownTimeout when it is unset or
// negative, and 0, which does not wait, when it is 0.
func drainTimeout(c configService) time.Duration { return shutdownTimeout(c, drainTimeoutKey) }

// teardownTimeout returns fsc.shutdown.teardownTimeout, read as drainTimeout reads its key.
func teardownTimeout(c configService) time.Duration { return shutdownTimeout(c, teardownTimeoutKey) }

func shutdownTimeout(c configService, key string) time.Duration {
	if c == nil || !c.IsSet(key) {
		return defaultShutdownTimeout
	}
	if d := c.GetDuration(key); d >= 0 {
		return d
	}
	return defaultShutdownTimeout
}

// Node is a struct that allows the developer to compose sequentially multiple SDKs.
// The struct offers also a service locator that the SDKs can use to register services.
type Node struct {
	registry driver.Registry
	config   configService
	id       string
	sdks     []driver.SDK
	cancel   context.CancelFunc
	// installed is set once Install has installed every SDK; migrated once Migrate ran.
	installed bool
	migrated  bool

	// stopMu guards stopped, which the first Stop call sets and closes when the shutdown has
	// finished.
	stopMu  sync.Mutex
	stopped chan struct{}

	// configErr is the error that loading the configuration failed with; see New.
	configErr error
}

// New returns a new node configured by the core.yaml it finds first in confPath, the working
// directory or /etc/hyperledger-labs/fabric-smart-client-node; when FSCNODE_CFG_PATH is set,
// only that directory is searched. Loading the file also configures the logging of the whole
// process. If no core.yaml is found, the node is built on an empty configuration and Install,
// Start, Migrate and Config return that error, so commands that need no configuration, such
// as `version`, still run. Any other configuration error is returned.
func New(confPath string) (*Node, error) {
	cfg, err := config.NewService(confPath)
	if !errors.Is(err, config.ErrConfigFileNotFound) {
		if err != nil {
			return nil, err
		}
		return newNode(cfg)
	}
	cfg, rawErr := (&config.Service{}).ProvideFromRaw(nil)
	if rawErr != nil {
		return nil, rawErr
	}
	n, rawErr := newNode(cfg)
	if rawErr != nil {
		return nil, rawErr
	}
	n.configErr = err
	return n, nil
}

func newNode(cfg *config.Service) (*Node, error) {
	registry := sdk.NewServiceRegistry()
	if err := registry.RegisterService(cfg); err != nil {
		return nil, err
	}

	return &Node{
		sdks:     []driver.SDK{},
		registry: registry,
		config:   cfg,
		id:       cfg.ID(),
	}, nil
}

// ID returns the node ID of the configuration the node was built with.
func (n *Node) ID() string {
	return n.id
}

// Install installs every SDK, in the order they were added, without starting any. Start
// calls it unless it has run: call it first to register views and services, through the
// registry the SDKs fill, before the node serves. Once it has succeeded, further calls do
// nothing. After a failure, build a new node: a second call would install again the SDKs
// that had succeeded.
func (n *Node) Install(ctx context.Context) (err error) {
	if n.configErr != nil {
		return n.configErr
	}
	if n.installed {
		return nil
	}
	if n.migrated {
		return errors.New("cannot install a migrated node; build a new node to start it")
	}
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("install triggered panic: %s\n%s", r, debug.Stack())
			err = errors.Errorf("install triggered panic: %s", r)
		}
	}()
	logger.Infof("installing sdks...")
	for _, p := range n.sdks {
		if err := p.Install(ctx); err != nil {
			return errors.Wrap(err, "failed installing platform")
		}
	}
	logger.Infof("installing sdks...done")
	n.installed = true
	return nil
}

// Start installs every SDK unless Install has run, then starts and post-starts them. The
// node context passed to the SDKs keeps the values of ctx but not its cancellation: only
// Stop ends it, after draining running views. After an error, call Stop to release what
// the SDKs started. Call Start at most once, and not concurrently with Stop: a stopped node
// must not be started again. A custom main runs a node with
//
//	if err := n.Start(ctx); err != nil { ... }
//	<-ctx.Done()
//	if err := n.Stop(context.WithoutCancel(ctx)); err != nil { ... }
func (n *Node) Start(ctx context.Context) (err error) {
	if err := n.Install(ctx); err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("start triggered panic: %s\n%s", r, debug.Stack())
			err = errors.Errorf("start triggered panic: %s", r)
		}
	}()

	ctx, n.cancel = context.WithCancel(context.WithoutCancel(ctx))

	// Start
	logger.Info("starting sdks...")
	for _, p := range n.sdks {
		if err := p.Start(ctx); err != nil {
			return errors.Wrap(err, "failed starting platform")
		}
	}
	logger.Infof("starting sdks...done")

	// PostStart
	logger.Info("post-starting sdks...")
	for _, p := range n.sdks {
		if err := p.PostStart(ctx); err != nil {
			return errors.Wrap(err, "failed post-starting platform")
		}
	}
	logger.Infof("Post-starting sdks...done")

	return nil
}

// Migrate installs every SDK without starting it, so no server, P2P or delivery
// starts: an SDK's Install provides, decorates and then initializes its modules,
// which builds their services and fills the registry, and no module's Start runs.
// It then opens every store through the driver.StoreOpener in the registry. If opts
// make migrate.CheckOnly true, it runs no schema step and fails if a store has steps
// pending; otherwise it runs the pending steps up to the first contract step, and the
// contract steps too with migrate.WithContract or on a fresh store, whatever
// skipCreateTable the persistences set; a pending Required contract step it does not
// run makes it fail with migrate.ErrContractPending. opts, such as
// migrate.WithContract and migrate.WithForgetOpeners, apply to every store opened
// during the call.
// Installing loads the node's identities, so Migrate needs the same configuration
// and key material as a running node.
// Stores opened only after Start, such as a channel's vault added at runtime,
// are not reached.
//
// Installing builds services that open stores, so with a check-only run a store
// with pending steps can fail Install. Migrate then still calls the StoreOpener if
// one was registered, so every store is reported, and joins both errors.
// Otherwise a failed Install ends Migrate, so no step runs on a node that cannot
// install.
//
// A panic in an SDK's Install or in the StoreOpener fails Migrate with an error.
//
// Migrate fails on a node that was installed or migrated, and a migrated node
// cannot be installed or started: build a new node to start after Migrate.
// Concurrent Migrate calls in one process run one after the other, because
// migrate options are passed process-wide through [migrate.SetProcessOptions].
func (n *Node) Migrate(ctx context.Context, opts ...migrate.Option) (err error) {
	if n.configErr != nil {
		return n.configErr
	}
	if n.installed || n.migrated {
		return errors.New("cannot migrate an installed or migrated node")
	}
	n.migrated = true
	var installErr error
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("migrate triggered panic: %s\n%s", r, debug.Stack())
			err = errors.Join(installErr, errors.Errorf("migrate triggered panic: %s", r))
		}
	}()
	checkOnly := migrate.CheckOnly(opts...)
	// The SDKs' store constructors take no migrate options, so the options reach
	// them process-wide.
	defer migrate.SetProcessOptions(opts...)()
	if err := forceSkipCreateTable(n.config, checkOnly); err != nil {
		return err
	}
	for _, p := range n.sdks {
		if err := p.Install(ctx); err != nil {
			if !checkOnly {
				return errors.WithMessage(err, "failed installing sdk")
			}
			installErr = errors.WithMessage(err, "failed installing sdk")
			break
		}
	}
	s, err := n.registry.GetService(new(driver.StoreOpener))
	if err != nil {
		if installErr != nil {
			return installErr
		}
		return errors.WithMessage(err, "no store opener registered; install the view SDK")
	}
	opener, ok := s.(driver.StoreOpener)
	if !ok {
		return errors.Errorf("unexpected store opener type [%T]", s)
	}
	return errors.Join(installErr, opener.OpenStores(ctx))
}

// forceSkipCreateTable sets skipCreateTable to skip on every persistence under
// fsc.persistences of c, overriding the configured value, so that one Migrate either
// prepares every store's schema or only checks it.
func forceSkipCreateTable(cs configService, skip bool) error {
	persistences, _ := cs.RawSubtree("fsc.persistences")
	overlay := map[string]any{}
	for name := range persistences {
		overlay[name] = map[string]any{"opts": map[string]any{"skipcreatetable": skip}}
	}
	// JSON is YAML, which MergeConfig parses.
	raw, err := json.Marshal(map[string]any{"fsc": map[string]any{"persistences": overlay}})
	if err != nil {
		return errors.Wrap(err, "failed encoding the skipCreateTable override")
	}
	return errors.WithMessage(cs.MergeConfig(raw), "failed overriding skipCreateTable")
}

// Stop shuts the node down and returns once it has stopped:
//  1. it drains: the driver.Drainer in the registry refuses new work and waits for running views up
//     to fsc.shutdown.drainTimeout; the view SDK's Drainer then cancels the views this node
//     initiated that still run;
//  2. it cancels the node context passed to Start;
//  3. it calls Stop on every SDK, in reverse install order, passing them one context that ends
//     at fsc.shutdown.teardownTimeout. Once it ends, the SDKs get one more second to release
//     what they hold; SDKs still stopping then are logged and left running.
//
// ctx bounds both waits: when it is done, the drain ends and the SDKs stop without waiting for
// what they run, closing their listeners all the same. Stop returns the errors of the SDKs'
// Stop, joined, and an error wrapping the teardown context's error when that context is done by
// the time the SDKs have stopped, as it is when ctx was cancelled. A drain that does not
// finish is logged, not returned.
//
// A call while a shutdown runs waits for it to finish and returns nil, or returns ctx.Err()
// when its own ctx is done first. Stop is safe to call on a node that was never started or
// failed to start.
func (n *Node) Stop(ctx context.Context) error {
	n.stopMu.Lock()
	first := n.stopped == nil
	if first {
		n.stopped = make(chan struct{})
	}
	stopped := n.stopped
	n.stopMu.Unlock()

	if !first {
		logger.Infof("shutdown in progress, waiting for it")
		select {
		case <-stopped:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	defer close(stopped)
	start := time.Now()

	n.drain(ctx, drainTimeout(n.config))

	if n.cancel != nil {
		n.cancel()
	}
	teardownCtx, cancel := context.WithTimeout(ctx, teardownTimeout(n.config))
	defer cancel()
	err := n.teardown(teardownCtx)
	logger.Infof("node stopped in %s", time.Since(start))
	return err
}

// drain runs the driver.Drainer registered in the registry, if any, for at most timeout; 0
// gives it a context that is already cancelled. The Drainer logs its own progress.
func (n *Node) drain(ctx context.Context, timeout time.Duration) {
	if n.registry == nil {
		return
	}
	s, err := n.registry.GetService(new(driver.Drainer))
	if err != nil {
		return
	}
	d, ok := s.(driver.Drainer)
	if !ok {
		return
	}
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		// No drain: cancelled at once, without the grace a timed-out drain gets.
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	}
	defer cancel()
	logger.Infof("draining running views...")
	if err := d.Drain(ctx); err != nil {
		logger.Warnf("draining running views...stopped before they finished: %s", err)
		return
	}
	logger.Infof("draining running views...done")
}

// releaseGrace is how long teardown waits, once ctx is done, for the SDKs to release what
// they hold: with a done ctx they skip their waits, so they return soon.
const releaseGrace = time.Second

// teardown stops the SDKs in reverse install order, until ctx is done and then for at most
// releaseGrace more. It returns the SDKs' errors joined, and an error wrapping ctx.Err() when
// ctx is done by the time they have stopped; the errors of SDKs still stopping are lost.
func (n *Node) teardown(ctx context.Context) error {
	done := make(chan error, 1)
	go func() {
		var errs []error
		for _, v := range slices.Backward(n.sdks) {
			if err := v.Stop(ctx); err != nil {
				logger.Errorf("failed stopping sdk [%T]: %s", v, err)
				errs = append(errs, errors.WithMessagef(err, "failed stopping sdk [%T]", v))
			}
		}
		done <- errors.Join(errs...)
	}()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-time.After(releaseGrace):
			logger.Warnf("sdks did not stop before the teardown ended: %s", ctx.Err())
		}
	}
	if ctx.Err() != nil {
		return errors.Join(errors.Wrap(ctx.Err(), "sdks did not stop before the teardown ended"), err)
	}
	return err
}

// InstallSDK adds an SDK to install and start with the others, after those added
// before it. It fails once Install has run.
func (n *Node) InstallSDK(p driver.SDK) error {
	if n.installed {
		return errors.New("failed installing platform, the node is already installed")
	}

	n.sdks = append(n.sdks, p)
	return nil
}

// Config returns the node's configuration, or the error that loading it failed with.
func (n *Node) Config() (driver.ConfigService, error) {
	if n.configErr != nil {
		return nil, n.configErr
	}
	configService, err := config.GetService(n.registry)
	if err != nil {
		return nil, err
	}
	return configService, nil
}

// RegisterService adds service to the node's service registry.
func (n *Node) RegisterService(service any) error {
	return n.registry.RegisterService(service)
}

// GetService returns the first service in the node's registry that matches the type of v, or
// the type v is if v is a reflect.Type; the error wraps view.ErrServiceNotFound if none does.
func (n *Node) GetService(v any) (any, error) {
	return n.registry.GetService(v)
}
