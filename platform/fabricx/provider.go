/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabricx

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic"
	gdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/driver/identity"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/protos"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

const (
	// DriverName is the name of the Chaguar driver; its transactions use the format
	// registered under this name. A network configured with driver "fabricx", its
	// deprecated alias, uses this driver too.
	DriverName = protos.Platform
)

type Provider struct {
	p *gdriver.Provider
}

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
