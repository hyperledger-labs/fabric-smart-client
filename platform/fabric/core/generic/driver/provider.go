/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/identity"
	gmetrics "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/metrics"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

var logger = logging.MustGetLogger()

type Provider struct {
	configProvider     config.Provider
	identityProvider   identity.Provider
	metricsProvider    metrics.Provider
	connState          *connstate.Metrics
	channelProvider    generic.ChannelProvider
	sigService         fdriver.SignerService
	mspManagerProvider identity.MSPManagerProvider
}

func NewProvider(
	configProvider config.Provider,
	metricsProvider metrics.Provider,
	connState *connstate.Metrics,
	endpointService identity.EndpointService,
	channelProvider generic.ChannelProvider,
	idProvider identity.ViewIdentityProvider,
	identityLoaders []identity.NamedIdentityLoader,
	signerKVS dbdriver.SignerInfoStore,
	auditInfoKVS dbdriver.AuditInfoStore,
	kvss *kvs.KVS,
) *Provider {
	deserializerManager := sig.NewMultiplexDeserializer()
	sigService := sig.NewService(deserializerManager, auditInfoKVS, signerKVS)
	return &Provider{
		configProvider:   configProvider,
		channelProvider:  channelProvider,
		identityProvider: identity.NewProvider(configProvider, endpointService),
		metricsProvider:  metricsProvider,
		connState:        connState,
		sigService:       sigService,
		mspManagerProvider: identity.NewMSPManagerProvider(
			configProvider,
			endpointService,
			sigService,
			identityLoaders,
			deserializerManager,
			idProvider,
			kvss,
		),
	}
}

func (d *Provider) New(network string, _ bool) (fdriver.FabricNetworkService, error) {
	logger.Debugf("creating new fabric network service for network [%s]", network)

	idProvider, err := d.identityProvider.New(network)
	if err != nil {
		return nil, err
	}

	// bridge services
	genericConfig, err := d.configProvider.GetConfig(network)
	if err != nil {
		return nil, err
	}

	mspService, err := d.mspManagerProvider.New(network)
	if err != nil {
		return nil, err
	}

	// The connection-state metrics are shared node-wide, so they are not owned by the network.
	m := gmetrics.NewMetrics(d.metricsProvider)
	m.ConnState = d.connState

	// New Network
	net, err := generic.NewNetwork(
		network,
		genericConfig,
		idProvider,
		mspService,
		d.sigService,
		m,
		d.channelProvider.NewChannel,
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed instantiating fabric service provider")
	}
	if err := net.Init(); err != nil {
		return nil, errors.Wrap(err, "failed to initialize fabric service provider")
	}

	return net, nil
}
