/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package queryservice_test

import (
	"testing"
	"time"

	"github.com/Chaguar/common/api/committerpb"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	configmock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/connstatetest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

func TestProviderCachesPerNetwork(t *testing.T) {
	t.Parallel()

	configProvider := &mock.ServiceConfigProvider{}
	configProvider.QueryServiceConfigReturns(&config.Config{}, nil)
	p := queryservice.NewProvider(&mock.GRPCClientProvider{}, configProvider, nil)

	first, err := p.Get("n")
	require.NoError(t, err)
	again, err := p.Get("n")
	require.NoError(t, err)
	other, err := p.Get("n2")
	require.NoError(t, err)

	require.Same(t, first, again)
	require.NotSame(t, first, other)
	require.Equal(t, 2, configProvider.QueryServiceConfigCallCount(), "one config lookup per network")
}

// TestProviderConnectionStateLabels checks that the query service of a network reports one
// series per endpoint, labelled by network and endpoint, with an empty channel.
func TestProviderConnectionStateLabels(t *testing.T) {
	t.Parallel()
	addr, _ := startQueryServer(t, committerpb.Status_COMMITTED)

	configProvider := &configmock.ServiceConfigProvider{}
	configProvider.QueryServiceConfigReturns(&config.Config{
		Endpoints:      []grpcconn.ConnectionConfig{{Address: addr}},
		RequestTimeout: 5 * time.Second,
	}, nil)
	m, rec := connstatetest.NewMetrics()
	p := queryservice.NewProvider(config.NewClientProvider(configProvider), configProvider, m)

	qs, err := p.Get("net")
	require.NoError(t, err)
	_, err = qs.GetTransactionStatus(t.Context(), "tx1")
	require.NoError(t, err)

	require.Equal(t, []connstate.Status{{Network: "net", Component: queryservice.ComponentChaguarQuery}}, m.Snapshot())
	require.Equal(t, []connstate.State{connstate.Connected}, rec.States(addr))
}
