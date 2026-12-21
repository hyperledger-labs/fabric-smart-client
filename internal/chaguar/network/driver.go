/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package network is the network-service driver of the Chaguar platform.
package network

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	fnetwork "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// Driver builds the Fabric network service of a Chaguar network: the Fabric network
// service with the Chaguar transaction manager.
type Driver struct {
	p *fnetwork.Driver
}

// NewDriver returns a Driver built from the services of the Fabric network driver.
func NewDriver(
	configProvider fns.Provider,
	metricsProvider metrics.Provider,
	connState *connstate.Metrics,
	endpointService identity.EndpointService,
	channelFactory fnetwork.ChannelFactory,
	idProvider identity.ViewIdentityProvider,
	kvss *kvs.KVS,
	signerKVS vstore.SignerInfoStore,
	auditInfoKVS vstore.AuditInfoStore,
	sigCacheSize int,
) *Driver {
	return &Driver{
		p: fnetwork.NewDriver(
			configProvider,
			metricsProvider,
			connState,
			endpointService,
			channelFactory,
			idProvider,
			signerKVS,
			auditInfoKVS,
			kvss,
			sigCacheSize,
		),
	}
}

// New returns the network service of name, built under ctx, with the Chaguar transaction
// manager set.
func (d *Driver) New(ctx context.Context, name string, b bool) (fdriver.FabricNetworkService, error) {
	net, err := d.p.New(ctx, name, b)
	if err != nil {
		return nil, err
	}

	txManager := transaction.NewManager(net)
	txManager.AddTransactionFactory(
		fdriver.EndorserTransaction,
		transaction.NewFactory(net),
	)

	genNet, ok := net.(*fnetwork.Network)
	if !ok {
		return nil, errors.Errorf("unexpected network type [%T]", net)
	}
	genNet.SetTransactionManager(txManager)

	return net, nil
}
