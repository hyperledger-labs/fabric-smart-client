/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package queryservice implements the query service interfaces of
// platform/fabricx/services/queryservice with the committer's gRPC query service.
package queryservice

import (
	"github.com/Chaguar/common/api/committerpb"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabricx/core/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/grpc_client_provider.go --fake-name GRPCClientProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice.GRPCClientProvider
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/query_service.go --fake-name QueryService github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/services/queryservice.QueryService

// The public interfaces this package implements.
type (
	QueryService          = queryservice.QueryService
	GRPCClientProvider    = queryservice.GRPCClientProvider
	ConfigTransactionInfo = queryservice.ConfigTransactionInfo
	Provider              = queryservice.Provider
)

// ServiceConfigProvider provides gRPC configuration for a given network.
//
//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/service_config_provider.go --fake-name ServiceConfigProvider . ServiceConfigProvider
type ServiceConfigProvider interface {
	// QueryServiceConfig returns the configuration for the query service for the specified network.
	QueryServiceConfig(network string) (*config.Config, error)
}

// NewProvider returns a Provider whose query services report their connection state to
// connState under the fabricx_query component; a nil connState reports nothing.
func NewProvider(grpcClientProvider GRPCClientProvider, configProvider ServiceConfigProvider, connState *connstate.Metrics) Provider {
	return &RemoteQueryServiceProvider{
		GRPCClientProvider: grpcClientProvider,
		ConfigProvider:     configProvider,
		ConnState:          connState,
	}
}

type RemoteQueryServiceProvider struct {
	GRPCClientProvider GRPCClientProvider
	ConfigProvider     ServiceConfigProvider
	ConnState          *connstate.Metrics
}

func (r *RemoteQueryServiceProvider) Get(network, channel string) (QueryService, error) {
	// Get config for the query service
	config, err := r.ConfigProvider.QueryServiceConfig(network)
	if err != nil {
		return nil, errors.Wrapf(err, "get config for [network=%s, channel=%s]", network, channel)
	}

	newClient := func(skip string) (committerpb.QueryServiceClient, string, error) {
		cc, err := r.GRPCClientProvider.QueryServiceClient(network, skip)
		if err != nil {
			return nil, "", errors.Wrapf(err, "get grpc client for query service [network=%s, channel=%s]", network, channel)
		}
		return committerpb.NewQueryServiceClient(cc), cc.Target(), nil
	}
	// newConn returns the series of the endpoint that answered a query.
	newConn := func(endpoint string) *connstate.Tracker {
		return r.ConnState.Tracker(network, channel, connstate.ComponentFabricxQuery, endpoint)
	}

	return NewRemoteQueryService(config, newClient, newConn), nil
}
