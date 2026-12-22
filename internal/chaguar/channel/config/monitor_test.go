/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	channelconfig "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config/mock"
	committerconfig "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/config"
	queryserviceimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice"
	queryservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/committer/queryservice/mock"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/connstatetest"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
)

func TestNewChannelConfigMonitor(t *testing.T) {
	t.Parallel()
	config := &channelconfig.Config{
		PollInterval:      1 * time.Minute,
		MaxRetries:        5,
		InitialRetryDelay: 1 * time.Second,
		MaxRetryDelay:     5 * time.Minute,
	}
	queryService := &mock.QueryService{}
	membershipService := &mock.MembershipService{}
	orderingService := &mock.OrderingService{}
	ledger := &mock.Ledger{}
	configService := &fdrivermock.ConfigService{}

	t.Run("successful creation", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			queryService,
			membershipService,
			orderingService,
			ledger,
			configService,
			"testnet",
			"mychannel",
		)
		require.NoError(t, err)
		require.NotNil(t, monitor)
		require.False(t, monitor.IsRunning())
	})

	t.Run("nil config", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			nil,
			queryService,
			membershipService,
			orderingService,
			ledger,
			configService,
			"testnet",
			"mychannel",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "config cannot be nil")
	})

	t.Run("nil query service", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			nil,
			membershipService,
			orderingService,
			ledger,
			configService,
			"testnet",
			"mychannel",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "queryService cannot be nil")
	})

	t.Run("nil membership service", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			queryService,
			nil,
			orderingService,
			ledger,
			configService,
			"testnet",
			"mychannel",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "membershipService cannot be nil")
	})

	t.Run("nil ordering service", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			queryService,
			membershipService,
			nil,
			ledger,
			configService,
			"testnet",
			"mychannel",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "orderingService cannot be nil")
	})

	t.Run("nil ledger", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService, orderingService, nil, configService, "testnet", "mychannel",
		)
		require.ErrorContains(t, err, "ledger cannot be nil")
		require.Nil(t, monitor)
	})

	t.Run("nil config service", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			queryService,
			membershipService,
			orderingService,
			ledger,
			nil,
			"testnet",
			"mychannel",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "configService cannot be nil")
	})

	t.Run("empty channel name", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config,
			queryService,
			membershipService,
			orderingService,
			ledger,
			configService,
			"testnet",
			"",
		)
		require.Error(t, err)
		require.Nil(t, monitor)
		require.Contains(t, err.Error(), "channel name cannot be empty")
	})
}

func TestServiceLifecycle(t *testing.T) {
	t.Parallel()
	config := &channelconfig.Config{
		PollInterval:      100 * time.Millisecond,
		MaxRetries:        2,
		InitialRetryDelay: 10 * time.Millisecond,
		MaxRetryDelay:     100 * time.Millisecond,
	}
	queryService := &mock.QueryService{}
	membershipService := &mock.MembershipService{}
	orderingService := &mock.OrderingService{}
	configService := &fdrivermock.ConfigService{}

	// Setup mock to return same version (no updates)
	queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
		Envelope: &cb.Envelope{},
		Version:  1,
	}, nil)

	t.Run("start and stop", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		// Initially not running
		require.False(t, monitor.IsRunning())

		// Start monitoring
		err = monitor.Start(context.Background())
		require.NoError(t, err)
		require.True(t, monitor.IsRunning())

		// Wait a bit for initial check
		time.Sleep(50 * time.Millisecond)

		// Stop monitoring
		err = monitor.Stop()
		require.NoError(t, err)
		require.False(t, monitor.IsRunning())
	})

	t.Run("start already running", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)
		defer func() {
			_ = monitor.Stop()
		}()

		// Try to start again
		err = monitor.Start(context.Background())
		require.Error(t, err)
		require.Contains(t, err.Error(), "already running")
	})

	t.Run("stop not running", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Stop()
		require.Error(t, err)
		require.Contains(t, err.Error(), "not running")
	})
}

func TestConfigurationUpdate(t *testing.T) {
	t.Parallel()
	config := &channelconfig.Config{
		PollInterval:      100 * time.Millisecond,
		MaxRetries:        2,
		InitialRetryDelay: 10 * time.Millisecond,
		MaxRetryDelay:     100 * time.Millisecond,
	}

	t.Run("successful update on new version", func(t *testing.T) {
		t.Parallel()
		queryService := &mock.QueryService{}
		membershipService := &mock.MembershipService{}
		orderingService := &mock.OrderingService{}
		configService := &fdrivermock.ConfigService{}

		envelope := &cb.Envelope{Payload: []byte("test")}
		orderers := []*grpcconn.ConnectionConfig{{Address: "orderer1:7050"}}

		// First call returns version 1, second call returns version 2, then keep returning version 2
		callCount := 0
		queryService.GetConfigTransactionCalls(func(context.Context) (*queryservice.ConfigTransactionInfo, error) {
			callCount++
			if callCount == 1 {
				return &queryservice.ConfigTransactionInfo{
					Envelope: envelope,
					Version:  0,
				}, nil
			}
			if callCount == 2 {
				return &queryservice.ConfigTransactionInfo{
					Envelope: envelope,
					Version:  1,
				}, nil
			}
			// Keep returning version 1 for subsequent calls
			return &queryservice.ConfigTransactionInfo{
				Envelope: envelope,
				Version:  1,
			}, nil
		})

		acceptUpdates(membershipService, "etcdraft", orderers)
		orderingService.ConfigureReturns(nil)

		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)

		// Wait for initial check and one poll cycle
		time.Sleep(250 * time.Millisecond)

		err = monitor.Stop()
		require.NoError(t, err)

		// Verify services were called at least the expected number of times
		// The monitor polls continuously, so we use GreaterOrEqual
		require.GreaterOrEqual(t, queryService.GetConfigTransactionCallCount(), 2)
		// Both version 1 and version 2 should trigger updates
		require.Equal(t, 2, membershipService.UpdateWithCallCount())
		require.Equal(t, 2, orderingService.ConfigureCallCount())

		// Verify correct parameters for the first call
		_, capturedOrderers := orderingService.ConfigureArgsForCall(0)
		require.Equal(t, orderers, capturedOrderers)
	})

	t.Run("no update on same version", func(t *testing.T) {
		t.Parallel()
		queryService := &mock.QueryService{}
		membershipService := &mock.MembershipService{}
		acceptUpdates(membershipService, "", nil)
		orderingService := &mock.OrderingService{}
		configService := &fdrivermock.ConfigService{}

		envelope := &cb.Envelope{Payload: []byte("test")}

		// Always return same version
		queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
			Envelope: envelope,
			Version:  1,
		}, nil)

		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)

		// Wait for initial check and one poll cycle
		time.Sleep(250 * time.Millisecond)

		err = monitor.Stop()
		require.NoError(t, err)

		// Verify query was called and initial version triggered one update
		require.Positive(t, queryService.GetConfigTransactionCallCount())
		// The first time we see version 1, it's treated as new (0 -> 1), so one update
		require.Equal(t, 1, membershipService.UpdateWithCallCount())
		require.Equal(t, 1, orderingService.ConfigureCallCount())
	})
}

func TestErrorHandling(t *testing.T) {
	t.Parallel()
	config := &channelconfig.Config{
		PollInterval:      50 * time.Millisecond,
		MaxRetries:        2,
		InitialRetryDelay: 10 * time.Millisecond,
		MaxRetryDelay:     50 * time.Millisecond,
	}

	t.Run("query service error with retry", func(t *testing.T) {
		t.Parallel()
		queryService := &mock.QueryService{}
		membershipService := &mock.MembershipService{}
		orderingService := &mock.OrderingService{}
		configService := &fdrivermock.ConfigService{}

		// Fail first two times, succeed third time, then keep succeeding
		callCount := 0
		queryService.GetConfigTransactionCalls(func(context.Context) (*queryservice.ConfigTransactionInfo, error) {
			callCount++
			if callCount <= 2 {
				return nil, errors.New("query error")
			}
			return &queryservice.ConfigTransactionInfo{
				Envelope: &cb.Envelope{},
				Version:  1,
			}, nil
		})

		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)

		// Wait for retries and initial success
		time.Sleep(150 * time.Millisecond)

		err = monitor.Stop()
		require.NoError(t, err)

		// Should have retried at least 3 times (2 failures + 1 success)
		require.GreaterOrEqual(t, queryService.GetConfigTransactionCallCount(), 3)
	})

	t.Run("membership update error", func(t *testing.T) {
		t.Parallel()
		queryService := &mock.QueryService{}
		membershipService := &mock.MembershipService{}
		orderingService := &mock.OrderingService{}
		configService := &fdrivermock.ConfigService{}

		envelope := &cb.Envelope{Payload: []byte("test")}
		queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
			Envelope: envelope,
			Version:  2,
		}, nil)

		membershipService.UpdateWithReturns(errors.New("membership error"))

		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)

		// Wait for initial check and retries
		time.Sleep(200 * time.Millisecond)

		err = monitor.Stop()
		require.NoError(t, err)

		// Should have tried to update membership multiple times (with retries)
		require.Greater(t, membershipService.UpdateWithCallCount(), 1)
	})

	t.Run("nil config transaction info", func(t *testing.T) {
		t.Parallel()
		queryService := &mock.QueryService{}
		membershipService := &mock.MembershipService{}
		orderingService := &mock.OrderingService{}
		configService := &fdrivermock.ConfigService{}

		queryService.GetConfigTransactionReturns(nil, nil)

		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		err = monitor.Start(context.Background())
		require.NoError(t, err)

		time.Sleep(100 * time.Millisecond)

		err = monitor.Stop()
		require.NoError(t, err)

		// Should not have called update services
		require.Equal(t, 0, membershipService.UpdateWithCallCount())
	})
}

func TestContextCancellation(t *testing.T) {
	t.Parallel()
	config := &channelconfig.Config{
		PollInterval:      1 * time.Second,
		MaxRetries:        5,
		InitialRetryDelay: 100 * time.Millisecond,
		MaxRetryDelay:     1 * time.Second,
	}

	queryService := &mock.QueryService{}
	membershipService := &mock.MembershipService{}
	orderingService := &mock.OrderingService{}
	configService := &fdrivermock.ConfigService{}

	queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{
		Envelope: &cb.Envelope{},
		Version:  1,
	}, nil)

	t.Run("context cancellation stops monitoring", func(t *testing.T) {
		t.Parallel()
		monitor, err := channelconfig.NewChannelConfigMonitor(
			config, queryService, membershipService,
			orderingService, &mock.Ledger{}, configService, "testnet", "mychannel",
		)
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		err = monitor.Start(ctx)
		require.NoError(t, err)
		require.True(t, monitor.IsRunning())

		// Cancel context
		cancel()

		// Wait for monitoring to stop
		time.Sleep(100 * time.Millisecond)

		// Monitor should still report running until Stop is called
		require.True(t, monitor.IsRunning())

		// Stop should succeed
		err = monitor.Stop()
		require.NoError(t, err)
		require.False(t, monitor.IsRunning())
	})
}

// Stop cancels a config query in flight: Stop returns without waiting for the query, which
// is neither retried nor logged as a failure.
func TestStopCancelsTheQueryInFlight(t *testing.T) { //nolint:paralleltest // swaps the package logger
	logs := channelconfig.RecordLogs(t)
	queryService := &mock.QueryService{}
	started := make(chan struct{})
	queryService.GetConfigTransactionCalls(func(ctx context.Context) (*queryservice.ConfigTransactionInfo, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	monitor, err := channelconfig.NewChannelConfigMonitor(&channelconfig.Config{
		PollInterval:      time.Hour,
		MaxRetries:        2,
		InitialRetryDelay: time.Millisecond,
		MaxRetryDelay:     time.Millisecond,
	}, queryService, &mock.MembershipService{}, &mock.OrderingService{}, &mock.Ledger{}, &fdrivermock.ConfigService{}, "testnet", "mychannel")
	require.NoError(t, err)
	require.NoError(t, monitor.Start(t.Context()))

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the monitor did not query")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- monitor.Stop() }()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Stop waits for the query in flight")
	}

	require.Equal(t, 1, queryService.GetConfigTransactionCallCount(), "a cancelled query is not retried")
	joined := strings.Join(logs.Messages(), "\n")
	require.NotContains(t, joined, "Operation failed", "a cancelled query is not logged as a retry")
	require.NotContains(t, joined, "config check failed", "a cancelled check is not logged as a failure")
}

func TestQueryService_MonitorReportsConnected(t *testing.T) {
	t.Parallel()
	m, rec := connstatetest.NewMetrics()
	client := &queryservicemock.FakeQueryServiceClient{}
	client.GetConfigTransactionReturnsOnCall(0, nil, status.Error(codes.Unavailable, "committer down"))
	client.GetConfigTransactionReturns(&applicationpb.ConfigTransaction{Version: 1}, nil)
	qs := queryserviceimpl.NewRemoteQueryService(&committerconfig.Config{RequestTimeout: time.Second}, func(*grpc.ClientConn) (committerpb.QueryServiceClient, *grpc.ClientConn, error) {
		return client, testConn(t, "committer"), nil
	}, func(endpoint string) *connstate.Tracker {
		return m.Tracker(connstate.Labels{Network: "testnet", Component: queryserviceimpl.ComponentChaguarQuery, Endpoint: endpoint})
	})

	monitor, err := channelconfig.NewChannelConfigMonitor(&channelconfig.Config{
		PollInterval:      time.Hour,
		MaxRetries:        2,
		InitialRetryDelay: 10 * time.Millisecond,
		MaxRetryDelay:     10 * time.Millisecond,
	}, qs, &mock.MembershipService{}, &mock.OrderingService{}, &mock.Ledger{}, &fdrivermock.ConfigService{}, "testnet", "mychannel")
	require.NoError(t, err)
	require.NoError(t, monitor.Start(t.Context()))
	t.Cleanup(func() { _ = monitor.Stop() })

	// The failed first poll reports nothing: the series is created by the first answer.
	require.Eventually(t, func() bool { return len(rec.States("committer")) == 1 }, time.Second, 10*time.Millisecond)
	require.Equal(t, 2, client.GetConfigTransactionCallCount())
	require.Equal(t, []connstate.State{connstate.Connected}, rec.States("committer"))
}

// testConn returns a connection to target that is never dialled; the client factories of
// these tests return it so the query service can name the endpoint that served a query.
func testConn(tb testing.TB, target string) *grpc.ClientConn {
	tb.Helper()
	cc, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = cc.Close() })
	return cc
}

// acceptUpdates makes m accept every update, passing consensusType and orderers
// to the ordering step as the orderer configuration of the update.
func acceptUpdates(m *mock.MembershipService, consensusType string, orderers []*grpcconn.ConnectionConfig) {
	m.UpdateWithCalls(func(_ *cb.Envelope, _ fconfig.Network, configure func(string, []*grpcconn.ConnectionConfig) error) error {
		return configure(consensusType, orderers)
	})
}
