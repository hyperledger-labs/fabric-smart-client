/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package queryservice implements the query service interfaces of
// platform/chaguar/services/queryservice with the committer's gRPC query service.
package queryservice

import (
	"github.com/Chaguar/common/api/committerpb"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	queryserviceapi "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

// ComponentChaguarQuery is the component label of the connection-state metrics for connections to the Chaguar query service.
const ComponentChaguarQuery = "chaguar_query"

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/grpc_client_provider.go --fake-name GRPCClientProvider . GRPCClientProvider

// ServiceConfigProvider provides gRPC configuration for a given network.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/service_config_provider.go --fake-name ServiceConfigProvider . ServiceConfigProvider
type ServiceConfigProvider interface {
	// QueryServiceConfig returns the configuration for the query service for the specified network.
	QueryServiceConfig(network string) (*config.Config, error)
}

// GRPCClientProvider provides gRPC client connections for a given network.
type GRPCClientProvider interface {
	// QueryServiceClient returns a gRPC client connection for the specified network,
	// avoiding skip, a connection it returned before, if another one is configured. A nil skip
	// skips nothing.
	QueryServiceClient(network string, skip *grpc.ClientConn) (*grpc.ClientConn, error)
}

// NewProvider returns a Provider whose query services report their connection state to
// connState under the chaguar_query component; a nil connState reports nothing.
func NewProvider(grpcClientProvider GRPCClientProvider, configProvider ServiceConfigProvider, connState *connstate.Metrics) queryserviceapi.Provider {
	r := &RemoteQueryServiceProvider{
		GRPCClientProvider: grpcClientProvider,
		ConfigProvider:     configProvider,
		ConnState:          connState,
	}
	r.services = lazy.NewProvider(func(k serviceKey) (queryserviceapi.QueryService, error) {
		return r.newQueryService(k.network, k.channel)
	})
	return r
}

type serviceKey struct{ network, channel string }

type RemoteQueryServiceProvider struct {
	GRPCClientProvider GRPCClientProvider
	ConfigProvider     ServiceConfigProvider
	ConnState          *connstate.Metrics

	services lazy.Provider[serviceKey, queryserviceapi.QueryService]
}

// Get returns the query service of network and channel, built on the first call and shared
// afterwards. A failed build is not cached, so the next call builds again.
func (r *RemoteQueryServiceProvider) Get(network, channel string) (queryserviceapi.QueryService, error) {
	return r.services.Get(serviceKey{network: network, channel: channel})
}

func (r *RemoteQueryServiceProvider) newQueryService(network, channel string) (queryserviceapi.QueryService, error) {
	// Get config for the query service
	cfg, err := r.ConfigProvider.QueryServiceConfig(network)
	if err != nil {
		return nil, errors.Wrapf(err, "get config for [network=%s, channel=%s]", network, channel)
	}

	newClient := func(skip *grpc.ClientConn) (committerpb.QueryServiceClient, *grpc.ClientConn, error) {
		cc, err := r.GRPCClientProvider.QueryServiceClient(network, skip)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "get grpc client for query service [network=%s, channel=%s]", network, channel)
		}
		return committerpb.NewQueryServiceClient(cc), cc, nil
	}
	// newConn returns the series of the endpoint that answered a query.
	newConn := func(endpoint string) *connstate.Tracker {
		return r.ConnState.Tracker(connstate.Labels{Network: network, Channel: channel, Component: ComponentChaguarQuery, Endpoint: endpoint})
	}

	return NewRemoteQueryService(cfg, newClient, newConn), nil
}
