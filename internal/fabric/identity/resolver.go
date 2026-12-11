/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identity

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type Resolver interface {
	GetIdentity(label string) (view.Identity, error)
}

type resolverProvider struct {
	resolver Resolver
}

func NewResolverProvider(resolver Resolver) (*resolverProvider, error) {
	return &resolverProvider{resolver: resolver}, nil
}

func (p *resolverProvider) Identity(label string) (view.Identity, error) {
	id, err := p.resolver.GetIdentity(label)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed getting identity [%s]", label)
	}
	return id, nil
}
