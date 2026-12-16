/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/fabric_network_service.go -fake-name FabricNetworkService . FabricNetworkService

// FabricNetworkService gives access to a Fabric network components
//
// Implemented by FSC only; methods may be added in minor releases.
type FabricNetworkService interface {
	// Name returns the name of the network.
	Name() string

	// OrderingService returns the service that submits transactions for ordering.
	OrderingService() Ordering

	// TransactionManager returns the transaction manager of the network.
	TransactionManager() TransactionManager

	// ProcessorManager returns the processor manager of the network.
	ProcessorManager() ProcessorManager

	// LocalMembership returns the identities this node uses on the network.
	LocalMembership() LocalMembership

	// IdentityProvider returns the identity provider of the network.
	IdentityProvider() IdentityProvider

	// Channel returns the channel whose name is the passed one.
	// If the empty string is passed, the default channel is returned, if defined.
	Channel(name string) (Channel, error)

	// SignerService returns the signers and verifiers of the network's identities.
	SignerService() vdriver.SigService

	// ConfigService returns the configuration of the network.
	ConfigService() ConfigService
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/fabric_network_service_provider.go -fake-name FabricNetworkServiceProvider . FabricNetworkServiceProvider

// FabricNetworkServiceProvider returns the network services of the networks a
// node is configured for.
//
// Implemented by FSC only; methods may be added in minor releases.
type FabricNetworkServiceProvider interface {
	// Names returns the names of the configured networks.
	Names() []string
	// DefaultName returns the name of the default network.
	DefaultName() string
	// FabricNetworkService returns the FabricNetworkService of the network named id, or of
	// the default network if id is empty. It returns an error naming the network if id names
	// no configured network, or one the Fabric module has not opened yet: the module opens
	// the configured networks in its Init.
	FabricNetworkService(id string) (FabricNetworkService, error)
}
