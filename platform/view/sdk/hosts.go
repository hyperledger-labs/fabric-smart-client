/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"strings"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/provider"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// HostProvidersGroup is the dig value group of the comm host providers, one per
// fsc.p2p.type. A HostProviderEntry provides into it.
const HostProvidersGroup = "fsc-host-providers"

// HostProviderConstructor builds the comm host provider of a node. The view module calls
// only the constructor of the type that fsc.p2p.type names.
type HostProviderConstructor func(config driver.ConfigService, endpointService *endpoint.Service, metricsProvider metrics.Provider, tracerProvider tracing.Provider) (host.GeneratorProvider, error)

// HostProvider builds the comm host of the nodes whose fsc.p2p.type is Type, compared
// case-insensitively.
type HostProvider struct {
	Type string
	New  HostProviderConstructor
}

// HostProviderEntry provides a HostProvider into the group HostProvidersGroup. A module
// provides one in Install to add a host type; the view module provides the entry of the
// websocket host. Two entries of the same type fail the SDK's Install, whatever
// fsc.p2p.type names, and so does an fsc.p2p.type no entry has.
type HostProviderEntry struct {
	dig.Out
	Provider HostProvider `group:"fsc-host-providers"`
}

// websocketHost is the entry of the built-in host.
func websocketHost() HostProviderEntry {
	return HostProviderEntry{Provider: HostProvider{
		Type: websocket.P2PCommunicationType,
		New: func(config driver.ConfigService, endpointService *endpoint.Service, metricsProvider metrics.Provider, tracerProvider tracing.Provider) (host.GeneratorProvider, error) {
			return provider.NewWebSocketHostProvider(config, endpointService, tracerProvider, metricsProvider)
		},
	}}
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

// newHostProvider builds the host provider of the type that fsc.p2p.type names.
func newHostProvider(in struct {
	dig.In
	Config          driver.ConfigService
	Providers       []HostProvider `group:"fsc-host-providers"`
	EndpointService *endpoint.Service
	Metrics         metrics.Provider
	Tracer          tracing.Provider
},
) (host.GeneratorProvider, error) {
	p, err := selectHostProvider(hostProviders{Config: in.Config, Providers: in.Providers})
	if err != nil {
		return nil, err
	}
	return p.New(in.Config, in.EndpointService, in.Metrics, in.Tracer)
}
