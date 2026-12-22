/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"crypto"
	"strings"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/routing"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/host/websocket/ws"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// HostProvider builds the comm host of the nodes whose fsc.p2p.type is Type, compared
// case-insensitively. The view module calls only the New of the type that fsc.p2p.type
// names.
type HostProvider struct {
	// Type is the fsc.p2p.type value whose host this provider builds.
	Type string
	// New builds the host factory from deps.
	New func(deps HostDeps) (commdriver.HostFactory, error)
}

// HostDeps are the node services a HostProvider builds its host factory from. The view
// module sets every field but IdentityKey, which is nil unless the KMS driver keeps the key
// out of a file; a HostProvider may rely on no other field being nil. Before New runs, the
// view module has added to Endpoint the public key extractor of PEM-encoded x509
// certificates, so a host for x509 identities needs to add no extractor of its own.
type HostDeps struct {
	// Config is the node's configuration.
	Config driver.ConfigService
	// Endpoint is the node's endpoint service.
	Endpoint *endpoint.Service
	// Metrics is the node's metrics provider.
	Metrics metrics.Provider
	// Tracing is the node's tracing provider.
	Tracing tracing.Provider
	// IdentityKey is the private key of the node's default identity when the KMS driver
	// keeps it out of fsc.identity.key.file, such as in an HSM; nil when the key is in that
	// file. A host that presents the identity certificate signs with IdentityKey when it is
	// set, or fails if it cannot.
	IdentityKey crypto.Signer
}

// HostProviderEntry provides a HostProvider into the group HostProvidersGroup. A module
// provides one in Install to add a host type; the view module provides the entry of the
// websocket host. Two entries of the same type fail the SDK's Install, whatever
// fsc.p2p.type names, and so does an fsc.p2p.type no entry has.
type HostProviderEntry struct {
	dig.Out
	// Provider is the host provider to add to the group.
	Provider HostProvider `group:"fsc-host-providers"`
}

// websocketHost is the entry of the built-in host.
func websocketHost() HostProviderEntry {
	return HostProviderEntry{Provider: HostProvider{
		Type: websocket.P2PCommunicationType,
		New: func(deps HostDeps) (commdriver.HostFactory, error) {
			return newWebSocketHostFactory(deps.Config, deps.Endpoint, deps.Tracing, deps.Metrics, deps.IdentityKey)
		},
	}}
}

// newWebSocketHostFactory registers the websocket ID synthesizer with endpointService and
// returns the factory of websocket hosts that config describes.
func newWebSocketHostFactory(config driver.ConfigService, endpointService *endpoint.Service, tracerProvider tracing.Provider, metricsProvider metrics.Provider, identityKey crypto.Signer) (commdriver.HostFactory, error) {
	r := routing.NewEndpointServiceIDRouter(endpointService)
	discovery := routing.NewServiceDiscovery(r, routing.Random())
	endpointService.SetPublicKeyIDSynthesizer(&websocket.PKIDSynthesizer{})
	restConfig, err := websocket.NewConfig(config, identityKey)
	if err != nil {
		return nil, err
	}
	streamProvider := ws.NewMultiplexedProvider(tracerProvider, metricsProvider, restConfig.MaxSubConns())
	streamProvider.MaxRecvMsgSize = restConfig.MaxRecvMsgSize()
	streamProvider.MaxSendMsgSize = restConfig.MaxSendMsgSize()
	streamProvider.Keepalive = ws.Keepalive{Interval: restConfig.KeepaliveInterval(), Timeout: restConfig.KeepaliveTimeout()}
	return websocket.NewHostFactory(restConfig, endpointService, discovery, streamProvider), nil
}

type hostProviders struct {
	dig.In
	Config    driver.ConfigService
	Providers []HostProvider `group:"fsc-host-providers"`
}

// selectHostProvider returns the provider of the host type that fsc.p2p.type names.
func selectHostProvider(in hostProviders) (HostProvider, error) {
	want := strings.ToLower(in.Config.GetString("fsc.p2p.type"))
	var found *HostProvider
	var types []string
	seen := make(map[string]bool, len(in.Providers))
	for i, p := range in.Providers {
		t := strings.ToLower(p.Type)
		if seen[t] {
			return HostProvider{}, errors.Errorf("two host providers for fsc.p2p.type [%s]", t)
		}
		seen[t] = true
		types = append(types, t)
		if t == want {
			found = &in.Providers[i]
		}
	}
	if found == nil {
		return HostProvider{}, errors.Errorf("unknown fsc.p2p.type [%s], expected one of %v", want, types)
	}
	return *found, nil
}

// checkHostProvider fails when fsc.p2p.type names no host provider, or two.
func checkHostProvider(in hostProviders) error {
	_, err := selectHostProvider(in)
	return err
}

// newHostFactory adds the x509 public key extractor to the endpoint service and builds the
// host factory of the type that fsc.p2p.type names.
func newHostFactory(in struct {
	dig.In
	Config          driver.ConfigService
	Providers       []HostProvider `group:"fsc-host-providers"`
	EndpointService *endpoint.Service
	Metrics         metrics.Provider
	Tracer          tracing.Provider
	Key             identityKey
},
) (commdriver.HostFactory, error) {
	p, err := selectHostProvider(hostProviders{Config: in.Config, Providers: in.Providers})
	if err != nil {
		return nil, err
	}
	if err := in.EndpointService.AddPublicKeyExtractor(&comm.PKExtractor{}); err != nil {
		return nil, err
	}
	return p.New(HostDeps{Config: in.Config, Endpoint: in.EndpointService, Metrics: in.Metrics, Tracing: in.Tracer, IdentityKey: in.Key.key})
}

// identityKey is the Key of the default identity, nil when the KMS driver leaves it in
// fsc.identity.key.file.
type identityKey struct {
	key crypto.Signer
}

// keyRecorder is a KMS driver that records the Key of the identity Driver loads.
type keyRecorder struct {
	kmsdriver.Driver
	key *identityKey
}

func (r keyRecorder) Load(ctx context.Context, c kmsdriver.Config) (*kmsdriver.Identity, error) {
	ident, err := r.Driver.Load(ctx, c)
	if err == nil {
		r.key.key = ident.Key
	}
	return ident, err
}
