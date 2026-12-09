/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package core

import (
	"context"
	"io"
	"maps"
	"slices"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var logger = logging.MustGetLogger()

// NamedDriver associates a driver.Driver implementation with the name a network's
// configuration (FSNConfig.Driver) can reference to select it.
type NamedDriver struct {
	Name string
	driver.Driver
}

// FSNProvider is the driver.FabricNetworkServiceProvider implementation: it lazily builds and
// caches, one per network name, the driver.FabricNetworkService for every Fabric network known
// to its Config, and supports adding further networks at runtime via AddNetwork.
type FSNProvider struct {
	config *Config

	networksMutex sync.Mutex
	configService DynamicConfigService
	networks      map[string]driver.FabricNetworkService
	drivers       map[string]driver.Driver
	validators    []NetworkConfigValidator

	// startMutex orders Start and AddNetwork; startCtx is the context Start was given,
	// nil until then.
	startMutex sync.Mutex
	startCtx   context.Context //nolint:containedctx // the node context the committers and deliveries of added networks run under
	setup      func(network string) error
}

// channelOpener is the part of a driver.FabricNetworkService that opens its channels.
type channelOpener interface {
	Open(ctx context.Context, channel string) error
}

// SetNetworkSetup makes Start and AddNetwork call setup with the name of each network before
// they open its channels, for what the network needs before blocks arrive, such as its default
// processor. Call it before Start.
func (p *FSNProvider) SetNetworkSetup(setup func(network string) error) {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	p.setup = setup
}

// NewFabricNetworkServiceProvider builds an FSNProvider from configService (scanned once, at
// construction time, to seed its Config), the set of named drivers available to instantiate
// each configured network, and the NetworkConfigValidators (if any) that every subsequent
// AddNetwork call on the returned provider must satisfy.
func NewFabricNetworkServiceProvider(configService DynamicConfigService, namedDrivers []NamedDriver, validators []NetworkConfigValidator) (*FSNProvider, error) {
	fnsConfig, err := NewConfig(configService)
	if err != nil {
		return nil, err
	}
	drivers := map[string]driver.Driver{}
	for _, d := range namedDrivers {
		drivers[d.Name] = d
	}
	provider := &FSNProvider{
		config:        fnsConfig,
		configService: configService,
		networks:      map[string]driver.FabricNetworkService{},
		drivers:       drivers,
		validators:    validators,
	}
	return provider, nil
}

// AddNetwork validates the given raw yaml configuration and, if it describes one or more new
// Fabric networks, merges it into the live configuration tree. Once Start has run, it then
// starts each new network as Start does: it opens its channels under ctx and starts their
// committers and deliveries under the context Start was given, which outlives ctx. Before
// Start, Start starts the new networks with the others.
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
	if p.startCtx == nil {
		return nil
	}
	for _, name := range p.config.Names() {
		if slices.Contains(before, name) {
			continue
		}
		if err := p.startNetwork(ctx, p.startCtx, name); err != nil {
			return err
		}
	}
	return nil
}

// Start starts every configured Fabric network: it runs the network setup, opens each
// configured channel under ctx, and starts the channel's committer and delivery service, which
// run until ctx ends or the channel closes.
func (p *FSNProvider) Start(ctx context.Context) error {
	p.startMutex.Lock()
	defer p.startMutex.Unlock()
	for _, name := range p.config.Names() {
		if err := p.startNetwork(ctx, ctx, name); err != nil {
			return err
		}
	}
	p.startCtx = ctx
	return nil
}

// startNetwork runs the setup of network, opens its channels under ctx, and starts their
// committers and deliveries under run.
func (p *FSNProvider) startNetwork(ctx, run context.Context, name string) error {
	fns, err := p.FabricNetworkService(name)
	if err != nil {
		return errors.Wrapf(err, "failed to start fabric network service [%s]", name)
	}
	if p.setup != nil {
		if err := p.setup(name); err != nil {
			return errors.WithMessagef(err, "failed setting up fabric network service [%s]", name)
		}
	}
	opener, ok := fns.(channelOpener)
	if !ok {
		return errors.Errorf("fabric network service [%s] of type [%T] cannot open channels", name, fns)
	}
	for _, channelName := range fns.ConfigService().ChannelIDs() {
		if err := opener.Open(ctx, channelName); err != nil {
			return errors.WithMessagef(err, "failed to open channel [%s] for fabric network service [%s]", channelName, name)
		}
		ch, err := fns.Channel(channelName)
		if err != nil {
			return errors.Wrapf(err, "failed to get channel [%s] for fabric network service [%s]", channelName, name)
		}
		logger.Debugf("start fabric [%s:%s]'s commit service...", name, channelName)
		if err := ch.Committer().Start(run); err != nil { //nolint:contextcheck // run outlives ctx: the committer runs until the node stops
			return errors.WithMessagef(err, "failed to start committer on channel [%s] for fabric network service [%s]", channelName, name)
		}
		logger.Debugf("start fabric [%s:%s]'s delivery service...", name, channelName)
		if err := ch.Delivery().Start(run); err != nil { //nolint:contextcheck // as for the committer
			return errors.WithMessagef(err, "failed to start delivery on channel [%s] for fabric network service [%s]", channelName, name)
		}
	}
	return nil
}

// Stop closes every channel that has been opened on every Fabric network instantiated so far
// (i.e. every network for which FabricNetworkService has been called at least once). Networks
// and channels that were never opened are not created. A network service is closed only if it
// implements io.Closer. A failure on one network does not prevent closing the others; the
// failures are returned joined.
func (p *FSNProvider) Stop() error {
	p.networksMutex.Lock()
	networks := maps.Clone(p.networks)
	p.networksMutex.Unlock()

	var errs []error
	for _, name := range p.config.Names() {
		closer, ok := networks[name].(io.Closer)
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

// Drivers returns a copy of the registered drivers map.
func (p *FSNProvider) Drivers() map[string]driver.Driver {
	return maps.Clone(p.drivers)
}

// FabricNetworkService returns the driver.FabricNetworkService for the given network name,
// instantiating and caching it on first access. If network is empty, the default network is
// used instead.
func (p *FSNProvider) FabricNetworkService(network string) (driver.FabricNetworkService, error) {
	p.networksMutex.Lock()
	defer p.networksMutex.Unlock()

	if len(network) == 0 {
		network = p.config.DefaultName()
	}

	net, ok := p.networks[network]
	if !ok {
		var err error
		net, err = p.newFNS(network)
		if err != nil {
			return nil, err
		}
		p.networks[network] = net
	}
	return net, nil
}

// newFNS instantiates the driver.FabricNetworkService for network by re-reading the live
// configuration (so that a network added at runtime via AddNetwork is picked up) and
// delegating to the driver named by its FSNConfig.Driver, or to every registered driver in
// turn if none is specified.
func (p *FSNProvider) newFNS(network string) (driver.FabricNetworkService, error) {
	fnsConfig, err := NewConfig(p.configService)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to load configuration")
	}

	netConfig, err := fnsConfig.Config(network)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to get configuration for [%s]", network)
	}
	if len(netConfig.Driver) != 0 {
		logger.Debugf("instantiate Fabric Network Service [%s] with driver [%s]", network, netConfig.Driver)
		// use the suggested driver
		driver, ok := p.drivers[netConfig.Driver]
		if !ok {
			return nil, errors.Errorf("driver [%s] is not registered", netConfig.Driver)
		}
		nw, err := driver.New(network, network == p.config.defaultName)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to create network [%s]", network)
		}
		return nw, nil
	}

	logger.Debugf("no driver specified for network [%s], try all", network)

	// try all available drivers
	for _, d := range p.drivers {
		nw, err := d.New(network, network == p.config.defaultName)
		if err != nil {
			logger.Warnf("failed to create network [%s]: %s", network, err)
			continue
		}
		if nw != nil {
			return nw, nil
		}
	}
	return nil, errors.Errorf("no network driver found for [%s]", network)
}

// GetFabricNetworkServiceProvider retrieves the driver.FabricNetworkServiceProvider registered
// with the given driver.Provider. The platform SDKs register none: it fails unless an
// application SDK registers *FSNProvider. Use fabric.GetNetworkServiceProvider otherwise.
func GetFabricNetworkServiceProvider(sp vdriver.Provider) (driver.FabricNetworkServiceProvider, error) {
	return lookup.Get[driver.FabricNetworkServiceProvider](sp)
}
