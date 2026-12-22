/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package websocket

import (
	"context"
	"crypto/tls"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/routing"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
)

// P2PCommunicationType is a string identifier for the websocket implementation of the p2p comm stack.
const P2PCommunicationType = "websocket"

type pkiExtractor interface {
	ExtractPKI(identity []byte) []byte
}

type endpointService interface {
	pkiExtractor
	Resolvers() []endpoint.ResolverInfo
	UpdateResolver(ctx context.Context, spec endpoint.ResolverSpec) (view.Identity, error)
}

type hostFactory struct {
	config          Config
	endpointService endpointService
	routing         routing.ServiceDiscovery
	streamProvider  StreamProvider
}

// NewHostFactory returns the factory of websocket hosts that listen and dial as config says,
// find peers through routing, and trust the CAs of the resolvers endpointService knows.
func NewHostFactory(config Config, endpointService endpointService, discovery routing.ServiceDiscovery, streamProvider StreamProvider) *hostFactory {
	return &hostFactory{
		config:          config,
		endpointService: endpointService,
		routing:         discovery,
		streamProvider:  streamProvider,
	}
}

// NewHost builds a new websocket P2P host, deriving the node ID from the configured
// identity and validating that mutual TLS is configured before constructing it. It returns an
// error if the identity cannot be loaded, the TLS configuration is missing or not mutual, or the
// host itself fails to build.
func (f *hostFactory) NewHost(context.Context) (driver.P2PHost, error) {
	raw, err := id.LoadIdentity(f.config.CertPath())
	if err != nil {
		return nil, errors.Wrapf(err, "failed to load identity in [%s]", f.config.CertPath())
	}
	nodeID := string(f.endpointService.ExtractPKI(raw))
	clientTLSConfig, err := f.config.ClientTLSConfig()
	if err != nil {
		return nil, errors.Wrap(err, "failed to build client TLS config")
	}
	serverTLSConfig, err := f.config.ServerTLSConfig(f)
	if err != nil {
		return nil, errors.Wrap(err, "failed to build server TLS config")
	}
	if clientTLSConfig == nil || serverTLSConfig == nil {
		return nil, errors.New("websocket p2p communication requires TLS and mutual TLS configuration")
	}
	if serverTLSConfig.ClientAuth != tls.RequireAndVerifyClientCert {
		return nil, errors.New("websocket p2p communication requires mutual TLS (client certificates)")
	}

	h, err := NewHost(nodeID, f.routing, f.streamProvider, f.config, f)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create p2p host")
	}
	return &hostWrapper{
		host:            h,
		endpointService: f.endpointService,
		nodeID:          nodeID,
	}, nil
}

// hostWrapper is the host hostFactory.NewHost returns: a host that also publishes its listen
// address to the endpoint service when it starts.
type hostWrapper struct {
	*host
	endpointService endpointService
	nodeID          string
}

func (h *hostWrapper) Start(ctx context.Context, newStreamCallback func(stream driver.P2PStream)) error {
	if err := h.host.Start(ctx, newStreamCallback); err != nil {
		return err
	}

	// Update the endpoint service with the actual address
	actualAddr := h.Addr()
	logger.Infof("Updating endpoint service for node [%s] with actual address [%s]", h.nodeID, actualAddr)
	_, err := h.endpointService.UpdateResolver(ctx, endpoint.ResolverSpec{Name: h.nodeID, Addresses: map[string]string{string(endpoint.P2PPort): actualAddr}, ID: []byte(h.nodeID)})
	if err != nil {
		logger.Errorf("failed to update endpoint service for node [%s]: %s", h.nodeID, err)
	}

	return nil
}

func (f *hostFactory) ExtraCAs() [][]byte {
	var extraCAs [][]byte
	for _, resolver := range f.endpointService.Resolvers() {
		extraCAs = append(extraCAs, resolver.ID)
	}
	return extraCAs
}
