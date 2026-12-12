/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package id provides the node's own identities: the default identity and the client
// identities from the configuration, and helpers to load and canonicalize them.
package id

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
)

var logger = logging.MustGetLogger()

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/id_sig_service.go -fake-name IDSigService . SigService

// SigService is the signer service the [Service] registers the default identity with.
//
// Implemented by FSC only; methods may be added in minor releases.
type SigService interface {
	// RegisterSigner binds signer and verifier to identity.
	RegisterSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier) error
}

// EndpointService resolves the labels passed to [Service.Identity].
//
// Implemented by FSC only; methods may be added in minor releases.
type EndpointService interface {
	// GetIdentity returns the identity of label or, if pkid is not empty, of pkid.
	GetIdentity(label string, pkid []byte) (view.Identity, error)
}

// Service holds the node's own identities: the default identity, loaded with a KMS driver and
// registered with the signer service, and the client identities of fsc.view.remote.clients.
type Service struct {
	config          driver.Config
	sigService      SigService
	endpointService EndpointService
	defaultID       view.Identity
	clients         []view.Identity
	kms             driver.Driver
}

// NewService loads the default identity with kms from the configuration and the client
// identities, and returns the service that holds them. It fails if any of them can't be loaded.
func NewService(config driver.Config, sigService SigService, endpointService EndpointService, kms driver.Driver) (*Service, error) {
	s := &Service{
		config:          config,
		sigService:      sigService,
		endpointService: endpointService,
		kms:             kms,
	}
	if err := s.Load(); err != nil {
		return nil, errors.Wrap(err, "failed loading identities")
	}
	return s, nil
}

// GetService returns the identity service registered in sp, or an error if there is none.
func GetService(sp view.ServiceProvider) (*Service, error) {
	return lookup.Get[*Service](sp)
}

// Load loads the default identity with the KMS driver, registers its signer with the signer
// service, and loads the client identities of fsc.view.remote.clients. NewService calls it.
func (s *Service) Load() error {
	if err := s.loadDefaultIdentity(); err != nil {
		return errors.WithMessage(err, "failed loading default identity")
	}

	if err := s.loadClientIdentities(); err != nil {
		return errors.WithMessage(err, "failed loading client identities")
	}

	return nil
}

// DefaultIdentity returns the identity the node signs with by default.
func (s *Service) DefaultIdentity() view.Identity {
	return s.defaultID
}

// Identity returns the identity the endpoint service holds for label, which it matches
// against resolver names, name.domain, aliases, addresses, identities and PKI IDs, or nil
// if none matches.
func (s *Service) Identity(label string) view.Identity {
	id, err := s.endpointService.GetIdentity(label, nil)
	if err != nil {
		// not a warning: the caller handles nil, and a view context also passes identities
		// that are not in the index, such as bound ephemerals, as labels
		logger.Debugf("no identity for label %q: %s", label, err)
		return nil
	}
	return id
}

// Clients returns the identities of fsc.view.remote.clients, the clients the remote view API
// accepts.
func (s *Service) Clients() []view.Identity {
	return s.clients
}

func (s *Service) loadDefaultIdentity() error {
	ctx := context.Background()
	ident, err := s.kms.Load(ctx, s.config)
	if err != nil {
		return errors.Wrap(err, "failed loading default signer")
	}

	if err := s.sigService.RegisterSigner(ctx, ident.ID, ident.Signer, ident.Verifier); err != nil {
		return errors.Wrap(err, "failed registering default identity signer")
	}
	s.defaultID = ident.ID
	return nil
}

func (s *Service) loadClientIdentities() error {
	// fsc.view.remote can only hold clients when the remote view API is enabled; the SDK
	// rejects the key otherwise before this runs.
	certs := s.config.GetStringSlice("fsc.view.remote.clients")
	var clients []view.Identity
	for _, cert := range certs {
		certPath := s.config.TranslatePath(cert)
		client, err := LoadIdentity(certPath)
		if err != nil {
			// A dropped allowlist entry would lock that caller out with no visible cause.
			return errors.Wrapf(err, "failed loading client cert [%s]", certPath)
		}
		clients = append(clients, client)
	}
	logger.Debugf("loaded [%d] client identities", len(clients))
	s.clients = clients
	return nil
}
