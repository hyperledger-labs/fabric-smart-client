/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fns

import (
	"context"
	"io"
	"slices"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var logger = logging.MustGetLogger()

// Driver creates the Fabric network services of one network driver.
type Driver interface {
	// New returns a new network service for network, which is the default network if
	// defaultNetwork is set. It loads what the network needs, such as its local identities
	// and endpoint resolvers, under ctx, which bounds the construction only: the returned
	// network does not keep it.
	New(ctx context.Context, network string, defaultNetwork bool) (driver.FabricNetworkService, error)
}

// DriversGroup is the dig group the Fabric and Chaguar modules provide their NamedDrivers
// into. Two drivers of one name in it fail the node at startup.
const DriversGroup = "fabric-platform-drivers"

// NamedDriver associates a Driver implementation with the name a network's
// configuration (FSNConfig.Driver) can reference to select it.
type NamedDriver = vdriver.NamedDriver[string, Driver]

// FSNProvider is the driver.FabricNetworkServiceProvider implementation: Open builds and
// caches, one per network name, the driver.FabricNetworkService for every Fabric network known
// to its Config, and AddNetwork does the same for networks added at runtime.
type FSNProvider struct {
	config *Config

	configService DynamicConfigService
	networks      lazy.Provider[networkInput, driver.FabricNetworkService]
	drivers       map[string]Driver
	validators    []NetworkConfigValidator

	// startMutex orders Open, Start and AddNetwork. opened reports that Open has run;
	// startCtx is the context Start was given, nil until then.
	startMutex sync.Mutex
	opened     bool
	startCtx   context.Context //nolint:containedctx // the node context the committers and deliveries of added networks run under
	setup      func(network string) error
}

// networkInput is what newFNS builds a network from: its name, which keys the cache, and the
// context the network is built under.
type networkInput struct {
	ctx  context.Context //nolint:containedctx // the context of the Open or AddNetwork that builds the network
	name string
}

// channelOpener is the part of a driver.FabricNetworkService that opens its channels.
type channelOpener interface {
	Open(ctx context.Context, channel string) error
}

// SetNetworkSetup makes Open and AddNetwork call setup with the name of each network before
// they open its channels, for what the network needs before blocks arrive, such as its default
// processor. Call it before Open.
func (p *FSNProvider) SetNetworkSetup(setup func(network string) error) {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	p.setup = setup
}

// NewFSNProvider builds an FSNProvider from configService (scanned once, at
// construction time, to seed its Config), the set of named drivers available to instantiate
// each configured network, and the NetworkConfigValidators (if any) that every subsequent
// AddNetwork call on the returned provider must satisfy.
func NewFSNProvider(configService DynamicConfigService, namedDrivers []NamedDriver, validators []NetworkConfigValidator) (*FSNProvider, error) {
	fnsConfig, err := NewConfig(configService)
	if err != nil {
		return nil, err
	}
	drivers := map[string]Driver{}
	for _, d := range namedDrivers {
		drivers[d.Name] = d.Driver
	}
	provider := &FSNProvider{
		config:        fnsConfig,
		configService: configService,
		drivers:       drivers,
		validators:    validators,
	}
	provider.networks = lazy.NewProviderWithKeyMapper(func(in networkInput) string { return in.name }, provider.newFNS)
	return provider, nil
}

// AddNetwork validates the given raw yaml configuration and, if it describes one or more new
// Fabric networks, merges it into the live configuration tree. Each new network then catches
// up with the others: once Open has run, AddNetwork builds the network and opens its channels
// under ctx as Open does;
// once Start has run, it also starts their committers and deliveries under the context Start
// was given, which outlives ctx. Before Open, Open and Start take the new networks with the
// others. On a failure the new networks stay configured, so adding them again fails because
// they already exist: the channels opened and the committers started before the failure keep
// running until Stop, and a new network after the failing one is neither opened nor started.
//
// The configuration is checked against the built-in Fabric naming rules for networks and
// channels, and against every NetworkConfigValidator this provider was configured with.
func (p *FSNProvider) AddNetwork(ctx context.Context, raw []byte) error {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	before := p.config.Names()
	if err := p.config.AddNetwork(raw, p.validators...); err != nil {
		return err
	}
	for _, name := range p.config.Names() {
		if slices.Contains(before, name) {
			continue
		}
		if p.opened {
			if err := p.openNetwork(ctx, name); err != nil {
				return err
			}
		}
		if p.startCtx != nil {
			if err := p.startNetwork(p.startCtx, name); err != nil { //nolint:contextcheck // the committers and deliveries outlive ctx and run until the node stops
				return err
			}
		}
	}
	return nil
}

// Open builds and opens every configured Fabric network under ctx: it builds the network
// service, which loads its identities, runs the network setup and opens each configured
// channel, which opens the channel's stores and replays its configuration. From then on
// FabricNetworkService returns the network.
// It starts nothing, so it runs in the Fabric module's Init: a module above it finds the
// channels open from its own Init on, and can configure them before Start delivers blocks.
func (p *FSNProvider) Open(ctx context.Context) error {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	for _, name := range p.config.Names() {
		if err := p.openNetwork(ctx, name); err != nil {
			return err
		}
	}
	p.opened = true
	return nil
}

// Start starts the committer and delivery service of every channel Open opened, which run until
// ctx ends or the channel closes.
func (p *FSNProvider) Start(ctx context.Context) error {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	if !p.opened {
		return errors.New("fabric networks not open; call Open before Start")
	}
	for _, name := range p.config.Names() {
		if err := p.startNetwork(ctx, name); err != nil {
			return err
		}
	}
	p.startCtx = ctx
	return nil
}

// openNetwork builds network, if not built yet, runs its setup and opens its channels under ctx.
func (p *FSNProvider) openNetwork(ctx context.Context, name string) error {
	nw, err := p.networks.Get(networkInput{ctx: ctx, name: name})
	if err != nil {
		return errors.Wrapf(err, "failed to open fabric network service [%s]", name)
	}
	if p.setup != nil {
		if err := p.setup(name); err != nil {
			return errors.WithMessagef(err, "failed setting up fabric network service [%s]", name)
		}
	}
	opener, ok := nw.(channelOpener)
	if !ok {
		return errors.Errorf("fabric network service [%s] of type [%T] cannot open channels", name, nw)
	}
	for _, channelName := range nw.ConfigService().ChannelIDs() {
		if err := opener.Open(ctx, channelName); err != nil {
			return errors.WithMessagef(err, "failed to open channel [%s] for fabric network service [%s]", channelName, name)
		}
	}
	return nil
}

// startNetwork starts the committer and delivery service of each channel of network under ctx.
func (p *FSNProvider) startNetwork(ctx context.Context, name string) error {
	nw, err := p.FabricNetworkService(name)
	if err != nil {
		return errors.Wrapf(err, "failed to start fabric network service [%s]", name)
	}
	for _, channelName := range nw.ConfigService().ChannelIDs() {
		ch, err := nw.Channel(channelName)
		if err != nil {
			return errors.Wrapf(err, "failed to get channel [%s] for fabric network service [%s]", channelName, name)
		}
		logger.Debugf("start fabric [%s:%s]'s commit service...", name, channelName)
		if err := ch.Committer().Start(ctx); err != nil {
			return errors.WithMessagef(err, "failed to start committer on channel [%s] for fabric network service [%s]", channelName, name)
		}
		logger.Debugf("start fabric [%s:%s]'s delivery service...", name, channelName)
		if err := ch.Delivery().Start(ctx); err != nil {
			return errors.WithMessagef(err, "failed to start delivery on channel [%s] for fabric network service [%s]", channelName, name)
		}
	}
	return nil
}

// Stop closes every channel that has been opened on every Fabric network instantiated so far, and
// waits for a network still being built to close it too. The networks stay cached, so a later
// FabricNetworkService returns the stopped one. Networks and channels that were never opened
// are not created. A network service is closed only if it implements io.Closer. A failure on one
// network does not prevent closing the others; the failures are returned joined. Closing a
// Fabric network also closes its local membership, which stops its idemix identity
// provisioning.
func (p *FSNProvider) Stop() error {
	var errs []error
	for _, name := range p.config.Names() {
		net, _ := p.networks.Await(networkInput{name: name})
		closer, ok := net.(io.Closer)
		if !ok {
			continue
		}
		if err := closer.Close(); err != nil {
			errs = append(errs, errors.WithMessagef(err, "failed stopping network [%s]", name))
		}
	}
	return errors.Join(errs...)
}

// Names returns the names of every currently configured Fabric network, including any added
// at runtime via AddNetwork.
func (p *FSNProvider) Names() []string {
	return p.config.Names()
}

// DefaultName returns the name of the default Fabric network.
func (p *FSNProvider) DefaultName() string {
	return p.config.DefaultName()
}

// FabricNetworkService returns the driver.FabricNetworkService of the given network name, as
// Open or AddNetwork built it; it builds nothing. If network is empty, the default network is
// used instead. It returns an error naming the network if no such network is configured, or
// if it is configured but has not been built yet: before Open, or while Open or AddNetwork is
// still building it, or after building it failed.
func (p *FSNProvider) FabricNetworkService(network string) (driver.FabricNetworkService, error) {
	if len(network) == 0 {
		network = p.config.DefaultName()
	}
	if nw, ok := p.networks.Peek(networkInput{name: network}); ok {
		return nw, nil
	}
	if _, err := p.config.Config(network); err != nil {
		return nil, err
	}
	return nil, errors.Errorf("fabric network [%s] is not open", network)
}

// newFNS builds the driver.FabricNetworkService of in.name under in.ctx by re-reading the
// live configuration (so that a network added at runtime via AddNetwork is picked up) and
// delegating to the driver named by its FSNConfig.Driver, the fabric driver if the network
// names none.
func (p *FSNProvider) newFNS(in networkInput) (driver.FabricNetworkService, error) {
	network := in.name
	fnsConfig, err := NewConfig(p.configService)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to load configuration")
	}

	netConfig, err := fnsConfig.Config(network)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to get configuration for [%s]", network)
	}
	logger.Debugf("instantiate Fabric Network Service [%s] with driver [%s]", network, netConfig.Driver)
	drv, ok := p.drivers[netConfig.Driver]
	if !ok {
		return nil, errors.Errorf("driver [%s] is not registered", netConfig.Driver)
	}
	nw, err := drv.New(in.ctx, network, network == p.config.defaultName)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create network [%s]", network)
	}
	return nw, nil
}

// GetFabricNetworkServiceProvider retrieves the driver.FabricNetworkServiceProvider registered
// with the given view.ServiceProvider. The platform SDKs register none: it fails unless an
// application SDK registers *FSNProvider. Use fabric.GetNetworkServiceProvider otherwise.
func GetFabricNetworkServiceProvider(sp view.ServiceProvider) (driver.FabricNetworkServiceProvider, error) {
	return lookup.Get[driver.FabricNetworkServiceProvider](sp)
}
