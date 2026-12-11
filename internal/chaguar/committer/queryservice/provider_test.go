/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package queryservice_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice/mock"
)

func TestProviderCachesPerNetworkAndChannel(t *testing.T) {
	t.Parallel()

	configProvider := &mock.ServiceConfigProvider{}
	configProvider.QueryServiceConfigReturns(&config.Config{}, nil)
	p := queryservice.NewProvider(&mock.GRPCClientProvider{}, configProvider, nil)

	first, err := p.Get("n", "c")
	require.NoError(t, err)
	again, err := p.Get("n", "c")
	require.NoError(t, err)
	other, err := p.Get("n", "c2")
	require.NoError(t, err)

	require.Same(t, first, again)
	require.NotSame(t, first, other)
	require.Equal(t, 2, configProvider.QueryServiceConfigCallCount(), "one config lookup per network and channel")
}
