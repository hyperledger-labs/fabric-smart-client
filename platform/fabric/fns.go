/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// DriverName is the name of the Fabric driver, the default of a network's
// fabric.<network>.driver key.
const DriverName = fabricpb.Platform

// NetworkService models a Fabric Network
type NetworkService struct {
	subscriber vdriver.Subscriber
	fns        driver.FabricNetworkService
	name       string

	// channels is keyed by the requested id; channelsByName shares one Channel between an id
	// and the name it resolves to.
	channels       lazy.Provider[string, *Channel]
	channelsByName lazy.Provider[driver.Channel, *Channel]
}

// NewNetworkService wraps fns, a network service of the driver, under name. Nodes get
// their network services from the NetworkServiceProvider; SDKs and tests built on
// FSC use NewNetworkService to wrap their own driver.FabricNetworkService.
func NewNetworkService(subscriber vdriver.Subscriber, fns driver.FabricNetworkService, name string) *NetworkService {
	n := &NetworkService{subscriber: subscriber, fns: fns, name: name}
	n.channelsByName = lazy.NewProviderWithKeyMapper(driver.Channel.Name, func(ch driver.Channel) (*Channel, error) {
		return NewChannel(n.subscriber, n.fns, ch), nil
	})
	n.channels = lazy.NewProvider(func(id string) (*Channel, error) {
		ch, err := n.fns.Channel(id)
		if err != nil {
			return nil, err
		}
		return n.channelsByName.Get(ch)
	})
	return n
}

// Channel returns the channel service for the passed id
func (n *NetworkService) Channel(id string) (*Channel, error) {
	return n.channels.Get(id)
}

// IdentityProvider returns the identity provider of this network
func (n *NetworkService) IdentityProvider() *IdentityProvider {
	return &IdentityProvider{
		localMembership: n.fns.LocalMembership(),
		ip:              n.fns.IdentityProvider(),
	}
}

// LocalMembership returns the local membership of this network
func (n *NetworkService) LocalMembership() *LocalMembership {
	return &LocalMembership{
		network: n.fns,
	}
}

// Ordering returns the ordering service of this network.
func (n *NetworkService) Ordering() *Ordering {
	return &Ordering{network: n.fns}
}

// Name of this network
func (n *NetworkService) Name() string {
	return n.name
}

// ProcessorManager returns the processor manager of this network
func (n *NetworkService) ProcessorManager() *ProcessorManager {
	return &ProcessorManager{pm: n.fns.ProcessorManager()}
}

// TransactionManager returns the transaction manager of this network
func (n *NetworkService) TransactionManager() *TransactionManager {
	return &TransactionManager{fns: n}
}

// SignerService returns the signature service of this network
func (n *NetworkService) SignerService() *SignerService {
	return &SignerService{sigService: n.fns.SignerService()}
}

// ConfigService returns the configuration of this network.
func (n *NetworkService) ConfigService() *ConfigService {
	return &ConfigService{confService: n.fns.ConfigService()}
}

// NetworkServiceProvider returns the [NetworkService] of each network the node is
// configured for. Get it with [GetNetworkServiceProvider]; [NewNetworkServiceProvider]
// is for the SDK that wires the node.
type NetworkServiceProvider struct {
	fnsProvider driver.FabricNetworkServiceProvider
	subscriber  vdriver.Subscriber

	// networkServices is keyed by the requested id; byName shares one NetworkService between
	// an id and the name it resolves to.
	networkServices lazy.Provider[string, *NetworkService]
	byName          lazy.Provider[driver.FabricNetworkService, *NetworkService]
}

// NewNetworkServiceProvider returns a provider that creates the [NetworkService] of a
// network on first use and returns the same one for its name and every id that resolves to it.
func NewNetworkServiceProvider(fnsProvider driver.FabricNetworkServiceProvider, subscriber vdriver.Subscriber) *NetworkServiceProvider {
	nsp := &NetworkServiceProvider{fnsProvider: fnsProvider, subscriber: subscriber}
	nsp.byName = lazy.NewProviderWithKeyMapper(driver.FabricNetworkService.Name, func(fns driver.FabricNetworkService) (*NetworkService, error) {
		return NewNetworkService(nsp.subscriber, fns, fns.Name()), nil
	})
	nsp.networkServices = lazy.NewProvider(func(id string) (*NetworkService, error) {
		fns, err := nsp.fnsProvider.FabricNetworkService(id)
		if err != nil {
			return nil, errors.WithMessagef(err, "failed to get Fabric Network Service for id [%s]", id)
		}
		return nsp.byName.Get(fns)
	})
	return nsp
}

// Names returns the names of the networks this node is configured for.
func (p *NetworkServiceProvider) Names() []string {
	return p.fnsProvider.Names()
}

// DefaultName returns the name of the default network.
func (p *NetworkServiceProvider) DefaultName() string {
	return p.fnsProvider.DefaultName()
}

// FabricNetworkService returns the [NetworkService] of the network named id, or of the
// default network if id is empty. It returns an error if id names no configured network, or
// one the Fabric module has not opened yet: the module opens the configured networks in its
// Init.
func (p *NetworkServiceProvider) FabricNetworkService(id string) (*NetworkService, error) {
	return p.networkServices.Get(id)
}

// GetNetworkServiceProvider returns the [NetworkServiceProvider] registered in sp, and an
// error if sp has none.
func GetNetworkServiceProvider(sp view.ServiceProvider) (*NetworkServiceProvider, error) {
	return lookup.Get[*NetworkServiceProvider](sp)
}

// GetFabricNetworkNames returns the names of the networks this node is configured for.
func GetFabricNetworkNames(sp view.ServiceProvider) ([]string, error) {
	provider, err := GetNetworkServiceProvider(sp)
	if err != nil {
		return nil, err
	}
	return provider.Names(), nil
}

// GetFabricNetworkService returns the Fabric Network Service for the passed id; an empty id
// selects the default network. It returns an error if id names no configured network, or one
// the Fabric module has not opened yet: the module opens the configured networks in its Init.
func GetFabricNetworkService(sp view.ServiceProvider, id string) (*NetworkService, error) {
	provider, err := GetNetworkServiceProvider(sp)
	if err != nil {
		return nil, err
	}
	fns, err := provider.FabricNetworkService(id)
	if err != nil {
		return nil, err
	}
	return fns, nil
}

// GetDefaultFNS returns the default Fabric Network Service
func GetDefaultFNS(sp view.ServiceProvider) (*NetworkService, error) {
	return GetFabricNetworkService(sp, "")
}

// GetDefaultChannel returns the default channel of the default fns
func GetDefaultChannel(sp view.ServiceProvider) (*NetworkService, *Channel, error) {
	network, err := GetDefaultFNS(sp)
	if err != nil {
		return nil, nil, err
	}
	channel, err := network.Channel("")
	if err != nil {
		return nil, nil, err
	}
	return network, channel, nil
}

// GetChannel returns the requested channel for the passed network
func GetChannel(sp view.ServiceProvider, network, channel string) (*NetworkService, *Channel, error) {
	fns, err := GetFabricNetworkService(sp, network)
	if err != nil {
		return nil, nil, err
	}
	ch, err := fns.Channel(channel)
	if err != nil {
		return nil, nil, err
	}
	return fns, ch, nil
}
