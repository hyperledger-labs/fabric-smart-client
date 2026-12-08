/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identity

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

type NamedIdentityLoader struct {
	Name string
	driver.IdentityLoader
}

type MSPManagerProvider interface {
	New(network string) (fdriver.LocalMembership, error)
}

// ViewIdentityProvider models the identity provider of the view platform
type ViewIdentityProvider interface {
	DefaultIdentity() view.Identity
}

type localMSPManagerProvider struct {
	configProvider      config.Provider
	endpointService     driver.BinderService
	sigService          driver.SignerService
	identityLoaders     []NamedIdentityLoader
	deserializerManager driver.DeserializerManager
	idProvider          ViewIdentityProvider
	kvss                *kvs.KVS
}

func NewMSPManagerProvider(
	configProvider config.Provider,
	endpointService EndpointService,
	sigService driver.SignerService,
	identityLoaders []NamedIdentityLoader,
	deserializerManager driver.DeserializerManager,
	idProvider ViewIdentityProvider,
	kvss *kvs.KVS,
) *localMSPManagerProvider {
	return &localMSPManagerProvider{
		configProvider:      configProvider,
		endpointService:     endpointService,
		sigService:          sigService,
		identityLoaders:     identityLoaders,
		deserializerManager: deserializerManager,
		idProvider:          idProvider,
		kvss:                kvss,
	}
}

func (p *localMSPManagerProvider) New(network string) (fdriver.LocalMembership, error) {
	genericConfig, err := p.configProvider.GetConfig(network)
	if err != nil {
		return nil, err
	}

	// Local MSP Manager
	mspService := msp.NewLocalMSPManager(
		genericConfig,
		p.kvss,
		p.sigService,
		p.endpointService,
		p.idProvider.DefaultIdentity(),
		p.deserializerManager,
		genericConfig.MSPCacheSize(),
	)
	for _, loader := range p.identityLoaders {
		mspService.PutIdentityLoader(loader.Name, loader.IdentityLoader)
	}
	// Driver.New, which builds the network, takes no context, so the local
	// identities are loaded under the background one.
	if err := mspService.Load(context.Background()); err != nil {
		return nil, errors.Wrap(err, "failed loading local msp service")
	}
	return mspService, nil
}
