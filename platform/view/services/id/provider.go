/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package id

import (
	"context"
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

var logger = logging.MustGetLogger()

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/config_provider.go -fake-name ConfigProvider . ConfigProvider

type ConfigProvider interface {
	GetPath(s string) string
	GetStringSlice(key string) []string
	TranslatePath(path string) string
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/sig_service.go -fake-name SigService . SigService

type SigService interface {
	RegisterSigner(ctx context.Context, identity view.Identity, signer driver.Signer, verifier driver.Verifier) error
}

type EndpointService interface {
	GetIdentity(label string, pkid []byte) (view.Identity, error)
}

type Provider struct {
	configProvider  ConfigProvider
	sigService      SigService
	endpointService EndpointService
	defaultID       view.Identity
	clients         []view.Identity
	kms             kmsdriver.Driver
}

func NewProvider(configProvider ConfigProvider, sigService SigService, endpointService EndpointService, kms kmsdriver.Driver) (*Provider, error) {
	p := &Provider{
		configProvider:  configProvider,
		sigService:      sigService,
		endpointService: endpointService,
		kms:             kms,
	}
	if err := p.Load(); err != nil {
		return nil, errors.Wrap(err, "failed loading identities")
	}
	return p, nil
}

func GetProvider(sp services.Provider) (*Provider, error) {
	s, err := sp.GetService(reflect.TypeFor[*Provider]())
	if err != nil {
		return nil, err
	}
	p, ok := s.(*Provider)
	if !ok {
		return nil, errors.Errorf("unexpected service type [%T] for id provider", s)
	}
	return p, nil
}

func (p *Provider) Load() error {
	if err := p.loadDefaultIdentity(); err != nil {
		return errors.WithMessage(err, "failed loading default identity")
	}

	if err := p.loadClientIdentities(); err != nil {
		return errors.WithMessage(err, "failed loading client identities")
	}

	return nil
}

func (p *Provider) DefaultIdentity() view.Identity {
	return p.defaultID
}

// Identity returns the identity the endpoint service holds for label, which it matches
// against resolver names, name.domain, aliases, addresses, identities and PKI IDs, or nil
// if none matches.
func (p *Provider) Identity(label string) view.Identity {
	id, err := p.endpointService.GetIdentity(label, nil)
	if err != nil {
		// not a warning: the caller handles nil, and a view context also passes identities
		// that are not in the index, such as bound ephemerals, as labels
		logger.Debugf("no identity for label %q: %s", label, err)
		return nil
	}
	return id
}

func (p *Provider) Clients() []view.Identity {
	return p.clients
}

func (p *Provider) loadDefaultIdentity() error {
	id, signer, verifier, err := p.kms.Load(p.configProvider)
	if err != nil {
		return errors.Wrap(err, "failed loading default signer")
	}

	if err := p.sigService.RegisterSigner(context.Background(), id, signer, verifier); err != nil {
		return errors.Wrap(err, "failed registering default identity signer")
	}
	p.defaultID = id
	return nil
}

func (p *Provider) loadClientIdentities() error {
	// fsc.view.remote can only hold clients when the remote view API is enabled; the SDK
	// rejects the key otherwise before this runs.
	certs := p.configProvider.GetStringSlice("fsc.view.remote.clients")
	var clients []view.Identity
	for _, cert := range certs {
		certPath := p.configProvider.TranslatePath(cert)
		client, err := LoadIdentity(certPath)
		if err != nil {
			// A dropped allowlist entry would lock that caller out with no visible cause.
			return errors.Wrapf(err, "failed loading client cert [%s]", certPath)
		}
		clients = append(clients, client)
	}
	logger.Debugf("loaded [%d] client identities", len(clients))
	p.clients = clients
	return nil
}
