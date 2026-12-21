/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vmetrics "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type Driver struct {
	configProvider      fns.Provider
	metricsProvider     vmetrics.Provider
	connState           *connstate.Metrics
	channelFactory      ChannelFactory
	sigService          *sig.Service
	endpointService     identity.EndpointService
	idProvider          identity.ViewIdentityProvider
	deserializerManager *sig.MultiplexDeserializer
	kvss                *kvs.KVS
}

func NewDriver(
	configProvider fns.Provider,
	metricsProvider vmetrics.Provider,
	connState *connstate.Metrics,
	endpointService identity.EndpointService,
	channelFactory ChannelFactory,
	idProvider identity.ViewIdentityProvider,
	signerKVS vstore.SignerInfoStore,
	auditInfoKVS vstore.AuditInfoStore,
	kvss *kvs.KVS,
	sigCacheSize int,
) *Driver {
	deserializerManager := sig.NewMultiplexDeserializer()
	return &Driver{
		configProvider:      configProvider,
		metricsProvider:     metricsProvider,
		connState:           connState,
		channelFactory:      channelFactory,
		sigService:          sig.NewService(deserializerManager, auditInfoKVS, signerKVS, sig.WithCacheSize(sigCacheSize)),
		endpointService:     endpointService,
		idProvider:          idProvider,
		deserializerManager: deserializerManager,
		kvss:                kvss,
	}
}

// New builds the network service of network, loading its endpoint resolvers and local
// identities under ctx.
func (d *Driver) New(ctx context.Context, network string, _ bool) (driver.FabricNetworkService, error) {
	logger.Debugf("creating new fabric network service for network [%s]", network)

	configService, err := d.configProvider.GetConfig(network)
	if err != nil {
		return nil, err
	}
	idProvider, err := identity.NewProvider(ctx, network, configService, d.endpointService)
	if err != nil {
		return nil, err
	}
	localMembership, err := identity.NewLocalMembership(
		ctx,
		configService,
		d.kvss,
		d.sigService,
		d.endpointService,
		d.idProvider,
		d.deserializerManager,
	)
	if err != nil {
		return nil, err
	}

	// The connection-state metrics are shared node-wide, so they are not owned by the network.
	m := metrics.NewMetrics(d.metricsProvider)
	m.ConnState = d.connState

	// New Network
	net, err := NewNetwork(
		network,
		configService,
		idProvider,
		localMembership,
		d.sigService,
		m,
		d.channelFactory.NewChannel,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed instantiating fabric service provider")
	}
	if err := net.Init(); err != nil {
		return nil, errors.Wrap(err, "failed to initialize fabric service provider")
	}

	return net, nil
}
