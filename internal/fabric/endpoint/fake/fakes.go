/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"context"
	"maps"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
)

type Config struct {
	ResolversList []config.Resolver
	ResolveErr    error
	TranslateFn   func(path string) string
}

func (c *Config) Resolvers() ([]config.Resolver, error) {
	if c.ResolveErr != nil {
		return nil, c.ResolveErr
	}
	return c.ResolversList, nil
}

func (c *Config) TranslatePath(path string) string {
	if c.TranslateFn != nil {
		return c.TranslateFn(path)
	}
	return path
}

type AddResolverCall struct {
	Name      string
	Domain    string
	Addresses map[string]string
	Aliases   []string
	ID        []byte
	RootID    view.Identity
}

type ResolverServiceBackend struct {
	AddPublicKeyExtractorErr error
	AddPublicKeyCalls        int

	AddResolverErr error
	AddResolverFn  func(name, domain string, addresses map[string]string, aliases []string, id []byte) (view.Identity, error)
	AddResolverIDs []view.Identity
	AddCalls       []AddResolverCall
}

func (r *ResolverServiceBackend) AddResolver(_ context.Context, spec endpoint.ResolverSpec) (view.Identity, error) {
	name, domain, addresses, aliases, id := spec.Name, spec.Domain, spec.Addresses, spec.Aliases, spec.ID
	call := AddResolverCall{
		Name:      name,
		Domain:    domain,
		Addresses: maps.Clone(addresses),
		Aliases:   append([]string(nil), aliases...),
		ID:        append([]byte(nil), id...),
	}
	if r.AddResolverErr != nil {
		r.AddCalls = append(r.AddCalls, call)
		return nil, r.AddResolverErr
	}

	var rootID view.Identity
	//nolint:gocritic // first branch declares its own err and returns early; rewriting to switch would bury that early return among plain assignment branches.
	if r.AddResolverFn != nil {
		var err error
		rootID, err = r.AddResolverFn(name, domain, addresses, aliases, id)
		call.RootID = rootID
		r.AddCalls = append(r.AddCalls, call)
		return rootID, err
	} else if len(r.AddResolverIDs) > 0 {
		next := r.AddResolverIDs[0]
		r.AddResolverIDs = r.AddResolverIDs[1:]
		rootID = next
	} else {
		rootID = view.Identity("root-id")
	}

	call.RootID = rootID
	r.AddCalls = append(r.AddCalls, call)
	return rootID, nil
}

func (r *ResolverServiceBackend) AddPublicKeyExtractor(_ endpoint.PublicKeyExtractor) error {
	r.AddPublicKeyCalls++
	return r.AddPublicKeyExtractorErr
}

type ResolverService struct {
	ID        view.Identity
	LastLabel string
}

func (s *ResolverService) GetIdentity(label string) view.Identity {
	s.LastLabel = label
	return s.ID
}

type EndpointService struct {
	ID        view.Identity
	Err       error
	CallCount int
	LastLabel string
	LastPKIID []byte
}

func (s *EndpointService) GetIdentity(label string, pkiID []byte) (view.Identity, error) {
	s.CallCount++
	s.LastLabel = label
	s.LastPKIID = pkiID
	return s.ID, s.Err
}
