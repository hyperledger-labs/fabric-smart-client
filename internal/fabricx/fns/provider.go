/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package fns is the network-service driver of the Chaguar platform.
package fns

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic"
	gdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// Provider builds the Fabric network service of a Chaguar network: the generic Fabric
// network service with the Chaguar transaction manager.
type Provider struct {
	p *gdriver.Provider
}

// NewProvider returns a Provider built from the services of the generic Fabric driver.
func NewProvider(
	configProvider config.Provider,
	metricsProvider metrics.Provider,
	connState *connstate.Metrics,
	endpointService identity.EndpointService,
	channelProvider generic.ChannelProvider,
	idProvider identity.ViewIdentityProvider,
	identityLoaders []identity.NamedIdentityLoader,
	kvss *kvs.KVS,
	signerKVS dbdriver.SignerInfoStore,
	auditInfoKVS dbdriver.AuditInfoStore,
) *Provider {
	return &Provider{
		p: gdriver.NewProvider(
			configProvider,
			metricsProvider,
			connState,
			endpointService,
			channelProvider,
			idProvider,
			identityLoaders,
			signerKVS,
			auditInfoKVS,
			kvss,
		),
	}
}

// New returns the network service of network, with the Chaguar transaction manager set.
func (d *Provider) New(network string, b bool) (fdriver.FabricNetworkService, error) {
	net, err := d.p.New(network, b)
	if err != nil {
		return nil, err
	}

	txManager := transaction.NewManager(net)
	txManager.AddTransactionFactory(
		fdriver.EndorserTransaction,
		transaction.NewFactory(net),
	)

	genNet, ok := net.(*generic.Network)
	if !ok {
		return nil, errors.Errorf("unexpected network type [%T]", net)
	}
	genNet.SetTransactionManager(txManager)

	return net, nil
}
