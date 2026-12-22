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
	// QueryServiceClient returns a gRPC client connection for the specified network. skip
	// is a connection it returned before, or nil. It returns the first connection, in
	// configuration order, that is neither skip nor failing; when every connection is skip
	// or failing, it returns the first one, which can be skip.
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
	r.services = lazy.NewProvider(r.newQueryService)
	return r
}

type RemoteQueryServiceProvider struct {
	GRPCClientProvider GRPCClientProvider
	ConfigProvider     ServiceConfigProvider
	ConnState          *connstate.Metrics

	services lazy.Provider[string, queryserviceapi.QueryService]
}

// Get returns the query service of network, built on the first call and shared by every
// channel of network afterwards. A failed build is not cached, so the next call builds again.
func (r *RemoteQueryServiceProvider) Get(network string) (queryserviceapi.QueryService, error) {
	return r.services.Get(network)
}

func (r *RemoteQueryServiceProvider) newQueryService(network string) (queryserviceapi.QueryService, error) {
	// Get config for the query service
	cfg, err := r.ConfigProvider.QueryServiceConfig(network)
	if err != nil {
		return nil, errors.Wrapf(err, "get config for [network=%s]", network)
	}

	newClient := func(skip *grpc.ClientConn) (committerpb.QueryServiceClient, *grpc.ClientConn, error) {
		cc, err := r.GRPCClientProvider.QueryServiceClient(network, skip)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "get grpc client for query service [network=%s]", network)
		}
		return committerpb.NewQueryServiceClient(cc), cc, nil
	}
	// newConn returns the series of the endpoint that answered a query.
	newConn := func(endpoint string) *connstate.Tracker {
		return r.ConnState.Tracker(connstate.Labels{Network: network, Component: ComponentChaguarQuery, Endpoint: endpoint})
	}

	return NewRemoteQueryService(cfg, newClient, newConn), nil
}
