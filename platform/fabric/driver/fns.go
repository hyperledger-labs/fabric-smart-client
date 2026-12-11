/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/fabric_network_service.go -fake-name FabricNetworkService . FabricNetworkService

// FabricNetworkService gives access to a Fabric network components
type FabricNetworkService interface {
	Name() string

	OrderingService() Ordering

	TransactionManager() TransactionManager

	ProcessorManager() ProcessorManager

	LocalMembership() LocalMembership

	IdentityProvider() IdentityProvider

	// Channel returns the channel whose name is the passed one.
	// If the empty string is passed, the default channel is returned, if defined.
	Channel(name string) (Channel, error)

	SignerService() vdriver.SigService

	ConfigService() ConfigService
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/fabric_network_service_provider.go -fake-name FabricNetworkServiceProvider . FabricNetworkServiceProvider

type FabricNetworkServiceProvider interface {
	Names() []string
	DefaultName() string
	// FabricNetworkService returns a FabricNetworkService instance for the passed parameters
	FabricNetworkService(id string) (FabricNetworkService, error)
}
