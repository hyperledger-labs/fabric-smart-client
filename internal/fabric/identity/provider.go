/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identity

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	mspdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type EndpointService interface {
	mspdriver.BinderService
	endpoint.Service
}

// NewProvider returns a new identity provider of network, whose configuration is c.
func NewProvider(ctx context.Context, network string, c fns.ConfigService, endpointService EndpointService) (driver.IdentityProvider, error) {
	resolverService, err := endpoint.NewResolverService(c, endpointService)
	if err != nil {
		return nil, errors.Wrap(err, "failed instantiating fabric endpoint resolver")
	}
	if err := resolverService.LoadResolvers(ctx); err != nil {
		return nil, errors.Wrapf(err, "failed loading endpoint resolvers of fabric network [%s]", network)
	}
	resolver, err := endpoint.NewResolver(resolverService, endpointService)
	if err != nil {
		return nil, errors.Wrap(err, "failed loading endpoint service")
	}

	// Identity Manager
	idProvider, err := NewResolverProvider(resolver)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating identity provider")
	}
	return idProvider, nil
}
