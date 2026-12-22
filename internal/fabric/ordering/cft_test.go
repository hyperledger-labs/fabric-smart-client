/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ordering

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	ab "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ordering/fake"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/connstatetest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

// newTestMetrics returns a *metrics.Metrics backed by working (no-op) counters,
// for tests that exercise a real Broadcast success path (which increments
// OrderedTransactions). A bare &metrics.Metrics{} has a nil Counter and panics
// there.
func newTestMetrics() *metrics.Metrics {
	return metrics.NewMetrics(&disabled.Provider{})
}

// fakeCFTServices provides orderer clients for testing
type fakeCFTServices struct {
	shouldFailClient    bool
	shouldFailStream    bool
	shouldFailBroadcast bool
	clientError         error
	streamError         error
	broadcastError      error
}

func (f *fakeCFTServices) OrdererClient(grpcconn.ConnectionConfig) (peerclient.OrdererClient, error) {
	if f.shouldFailClient {
		if f.clientError != nil {
			return nil, f.clientError
		}
		return nil, errors.New("client creation failed")
	}
	return &fakeCFTClient{
		shouldFailStream:    f.shouldFailStream,
		shouldFailBroadcast: f.shouldFailBroadcast,
		streamError:         f.streamError,
		broadcastError:      f.broadcastError,
	}, nil
}

type fakeCFTClient struct {
	peerclient.Client
	shouldFailStream    bool
	shouldFailBroadcast bool
	streamError         error
	broadcastError      error
	closed              bool
}

func (f *fakeCFTClient) OrdererClient(context.Context) (ab.AtomicBroadcastClient, error) {
	if f.shouldFailStream {
		if f.streamError != nil {
			return nil, f.streamError
		}
		return nil, errors.New("stream creation failed")
	}
	return &fakeCFTAB{
		shouldFailBroadcast: f.shouldFailBroadcast,
		broadcastError:      f.broadcastError,
	}, nil
}

func (f *fakeCFTClient) Close() {
	f.closed = true
}

type fakeCFTAB struct {
	shouldFailBroadcast bool
	broadcastError      error
}

func (f fakeCFTAB) Broadcast(context.Context, ...grpc.CallOption) (grpc.BidiStreamingClient[cb.Envelope, ab.BroadcastResponse], error) {
	if f.shouldFailBroadcast {
		if f.broadcastError != nil {
			return nil, f.broadcastError
		}
		return nil, errors.New("broadcast stream creation failed")
	}
	return &fakeCFTStream{status: cb.Status_SUCCESS}, nil
}

func (fakeCFTAB) Deliver(context.Context, ...grpc.CallOption) (grpc.BidiStreamingClient[cb.Envelope, ab.DeliverResponse], error) {
	return nil, nil
}

type fakeCFTStream struct {
	grpc.BidiStreamingClient[cb.Envelope, ab.BroadcastResponse]
	sendErr  error
	recvErr  error
	status   cb.Status
	sendCall int
	recvCall int
	mu       sync.Mutex
}

func (f *fakeCFTStream) Send(*cb.Envelope) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendCall++
	return f.sendErr
}

func (f *fakeCFTStream) Recv() (*ab.BroadcastResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recvCall++
	if f.recvErr != nil {
		return nil, f.recvErr
	}
	return &ab.BroadcastResponse{Status: f.status}, nil
}

func (*fakeCFTStream) CloseSend() error {
	return nil
}

// TestCFTBroadcaster_NewCFTBroadcaster tests the constructor
func TestCFTBroadcaster_NewCFTBroadcaster(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		poolSize    int
		networkName string
	}{
		{
			name:        "creates broadcaster with valid pool size",
			poolSize:    4,
			networkName: "test-network",
		},
		{
			name:        "creates broadcaster with pool size 1",
			poolSize:    1,
			networkName: "single-pool",
		},
		{
			name:        "creates broadcaster with large pool",
			poolSize:    100,
			networkName: "large-pool",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := &fake.ConfigService{
				PoolSizeValue:    tt.poolSize,
				NetworkNameValue: tt.networkName,
			}
			m := newTestMetrics()

			b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, m)

			require.NotNil(t, b)
			require.Equal(t, tt.networkName, b.NetworkID)
			require.Equal(t, cfg, b.ConfigService)
			require.NotNil(t, b.OrdererClients)
			require.NotNil(t, b.connections)
			require.NotNil(t, b.connSem)
			require.Equal(t, m, b.metrics)
			require.Equal(t, tt.poolSize, cap(b.connections))
		})
	}

	t.Run("pool size that is not positive uses the default", func(t *testing.T) {
		t.Parallel()
		for _, size := range []int{0, -1} {
			b := NewCFTBroadcaster(&fake.ConfigService{PoolSizeValue: size}, &fakeCFTServices{}, newTestMetrics())
			require.Equal(t, defaultConnectionPoolSize, cap(b.connections), "pool size %d", size)
		}
	})
}

// TestCFTBroadcaster_Broadcast_Success tests successful broadcast scenarios
func TestCFTBroadcaster_Broadcast_Success(t *testing.T) {
	t.Parallel()

	t.Run("successful broadcast on first attempt", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		m := newTestMetrics()
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, m)

		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
	})

	t.Run("successful broadcast with pooled connection", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		m := newTestMetrics()
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, m)

		// First broadcast creates connection
		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)

		// Second broadcast should reuse connection
		err = b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
	})
}

// TestCFTBroadcaster_Broadcast_Failures tests failure scenarios
func TestCFTBroadcaster_Broadcast_Failures(t *testing.T) {
	t.Parallel()

	t.Run("no orderer configured", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "no orderer configured")
	})

	t.Run("client creation fails", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		services := &fakeCFTServices{
			shouldFailClient: true,
			clientError:      errors.New("connection refused"),
		}
		b := NewCFTBroadcaster(cfg, services, nil)

		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to send transaction to orderer")
	})

	t.Run("stream creation fails", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		services := &fakeCFTServices{
			shouldFailStream: true,
			streamError:      errors.New("stream error"),
		}
		b := NewCFTBroadcaster(cfg, services, nil)

		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to send transaction to orderer")
	})
}

// TestCFTBroadcaster_Broadcast_Retries tests retry logic
func TestCFTBroadcaster_Broadcast_Retries(t *testing.T) {
	t.Parallel()

	t.Run("succeeds on retry after send failure", func(t *testing.T) {
		t.Parallel()

		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}

		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())

		// First broadcast succeeds and pools connection
		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)

		// Now replace pooled connection with one that fails on send
		// Get the pooled connection
		conn := <-b.connections

		// Replace with failing stream
		conn.Stream = &fakeCFTStream{sendErr: errors.New("temporary failure")}
		b.connections <- conn

		// This broadcast will fail on first attempt (using pooled connection)
		// then retry with a new connection and succeed
		err = b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
	})

	t.Run("fails after exhausting retries", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		services := &fakeCFTServices{
			shouldFailClient: true,
		}
		b := NewCFTBroadcaster(cfg, services, nil)

		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to send transaction to orderer")
	})
}

// TestCFTBroadcaster_Broadcast_RetryWaitHonorsContext checks that the wait between
// attempts ends with the context instead of running the full retry interval.
func TestCFTBroadcaster_Broadcast_RetryWaitHonorsContext(t *testing.T) {
	t.Parallel()
	cfg := &fake.ConfigService{
		PoolSizeValue:      4,
		RetriesValue:       3,
		RetryIntervalValue: time.Hour,
		NetworkNameValue:   "test-network",
		OrderersValue:      []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
	}
	b := NewCFTBroadcaster(cfg, &fakeCFTServices{shouldFailClient: true, clientError: errors.New("connection refused")}, nil)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := b.Broadcast(ctx, &cb.Envelope{})

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "connection refused", "the last attempt's error is kept")
	require.Less(t, time.Since(start), 10*time.Second)
}

// reportingConfigService records every address passed to ReportFailure.
type reportingConfigService struct {
	*fake.ConfigService
	reported []string
}

func (r *reportingConfigService) ReportFailure(address string) {
	r.reported = append(r.reported, address)
}

func TestCFTBroadcaster_Broadcast_ReportsFailures(t *testing.T) {
	t.Parallel()

	newConfig := func() *reportingConfigService {
		return &reportingConfigService{ConfigService: &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}}
	}

	t.Run("broken connection", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig()
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())
		require.NoError(t, b.Broadcast(t.Context(), &cb.Envelope{}))

		conn := <-b.connections
		conn.Stream = &fakeCFTStream{sendErr: errors.New("orderer went away")}
		b.connections <- conn

		require.NoError(t, b.Broadcast(t.Context(), &cb.Envelope{}))
		require.Equal(t, []string{"orderer-1"}, cfg.reported)
	})

	// Each step of opening a connection reports the orderer when it fails, once per retry.
	for name, services := range map[string]*fakeCFTServices{
		"client creation fails": {shouldFailClient: true},
		"orderer client fails":  {shouldFailStream: true},
		"stream fails":          {shouldFailBroadcast: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := newConfig()
			b := NewCFTBroadcaster(cfg, services, nil)
			require.Error(t, b.Broadcast(t.Context(), &cb.Envelope{}))
			require.Equal(t, []string{"orderer-1", "orderer-1"}, cfg.reported)
		})
	}

	t.Run("rejection is not a failure", func(t *testing.T) {
		t.Parallel()
		cfg := newConfig()
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())
		require.NoError(t, b.Broadcast(t.Context(), &cb.Envelope{}))

		conn := <-b.connections
		conn.Stream = &fakeCFTStream{status: cb.Status_BAD_REQUEST}
		b.connections <- conn

		require.Error(t, b.Broadcast(t.Context(), &cb.Envelope{}))
		require.Empty(t, cfg.reported)
	})
}

// TestCFTBroadcaster_Broadcast_ZeroRetries is a regression test: when
// BroadcastNumRetries returns 0, the retry loop body never runs, so nothing
// ever assigns lastErr. errors.Wrap(err, ...) with a nil err returns nil (per
// github.com/pkg/errors semantics), which used to make Broadcast silently
// report success without ever attempting to send.
func TestCFTBroadcaster_Broadcast_ZeroRetries(t *testing.T) {
	t.Parallel()

	cfg := &fake.ConfigService{
		PoolSizeValue:    4,
		RetriesValue:     0,
		NetworkNameValue: "test-network",
		OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
	}
	b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

	err := b.Broadcast(t.Context(), &cb.Envelope{})
	require.Error(t, err, "zero configured retries must not be reported as success")
	require.Contains(t, err.Error(), "no attempt made to send transaction to orderer")
}

// TestCFTBroadcaster_Broadcast_OrdererRejection is a regression test: when the
// orderer responds with a non-SUCCESS status but Send/Recv return no
// transport error, Broadcast used to call errors.Wrapf(err, ...) with a nil
// err, which (per github.com/pkg/errors semantics) returns nil. That made
// Broadcast report success to the caller for a transaction the orderer
// actually rejected (e.g. BAD_REQUEST, FORBIDDEN, SERVICE_UNAVAILABLE) - the
// caller has no way to know its transaction was dropped. BFT's equivalent
// branch uses fmt.Errorf and does not share this defect.
func TestCFTBroadcaster_Broadcast_OrdererRejection(t *testing.T) {
	t.Parallel()

	rejectionStatuses := []cb.Status{
		cb.Status_BAD_REQUEST,
		cb.Status_FORBIDDEN,
		cb.Status_SERVICE_UNAVAILABLE,
	}

	for _, st := range rejectionStatuses {
		t.Run(cb.Status_name[int32(st)], func(t *testing.T) {
			t.Parallel()
			cfg := &fake.ConfigService{
				PoolSizeValue:    4,
				RetriesValue:     3,
				NetworkNameValue: "test-network",
				OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
			}
			services := &fakeCFTServices{}
			b := NewCFTBroadcaster(cfg, services, newTestMetrics())

			// Pre-seed the pool with a connection whose stream reports a
			// rejection status with no Send/Recv error, so the first attempt
			// hits the buggy branch directly (no retries involved).
			conn, err := b.getConnection(t.Context())
			require.NoError(t, err)
			conn.Stream = &fakeCFTStream{status: st}
			b.releaseConnection(conn)

			err = b.Broadcast(t.Context(), &cb.Envelope{})
			require.Error(t, err, "orderer rejection (status %s) must surface as an error, not be silently swallowed", cb.Status_name[int32(st)])
			require.Contains(t, err.Error(), "failed broadcasting")
			require.Contains(t, err.Error(), cb.Status_name[int32(st)])
		})
	}
}

// TestCFTBroadcaster_GetConnection tests connection acquisition
func TestCFTBroadcaster_GetConnection(t *testing.T) {
	t.Parallel()

	t.Run("reuses pooled connection", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		// Create and pool a connection
		conn1, err := b.getConnection(t.Context())
		require.NoError(t, err)
		require.NotNil(t, conn1)

		b.releaseConnection(conn1)

		// Get connection again - should reuse
		conn2, err := b.getConnection(t.Context())
		require.NoError(t, err)
		require.Same(t, conn1, conn2)
	})

	t.Run("creates new connection when pool empty", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		conn, err := b.getConnection(t.Context())
		require.NoError(t, err)
		require.NotNil(t, conn)
		require.NotNil(t, conn.Stream)
		require.NotNil(t, conn.Client)
	})

	t.Run("fails when no orderer configured", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		_, err := b.getConnection(t.Context())
		require.Error(t, err)
		require.Contains(t, err.Error(), "no orderer configured")
	})

	t.Run("fails when client creation fails", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		services := &fakeCFTServices{
			shouldFailClient: true,
			clientError:      errors.New("connection error"),
		}
		b := NewCFTBroadcaster(cfg, services, nil)

		_, err := b.getConnection(t.Context())
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed creating orderer client")
	})

	t.Run("fails when stream creation fails", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		services := &fakeCFTServices{
			shouldFailStream: true,
			streamError:      errors.New("stream error"),
		}
		b := NewCFTBroadcaster(cfg, services, nil)

		_, err := b.getConnection(t.Context())
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to new a broadcast")
	})
}

// TestCFTBroadcaster_GetConnection_SemaphoreNotLeakedOnFailure is a regression
// test: every error return in getConnection after a successful
// connSem.Acquire ("no orderer configured", client creation, broadcast-client
// creation, stream creation) used to skip releasing the acquired slot. Enough
// consecutive failures of a given kind permanently shrank the pool by that
// many slots, and exhausting the whole pool this way would deadlock every
// future call waiting on the semaphore.
func TestCFTBroadcaster_GetConnection_SemaphoreNotLeakedOnFailure(t *testing.T) {
	t.Parallel()

	const poolSize = 3

	newBroadcaster := func(services Services, hasOrderer bool) *CFTBroadcaster {
		cfg := &fake.ConfigService{
			PoolSizeValue:    poolSize,
			NetworkNameValue: "test-network",
		}
		if hasOrderer {
			cfg.OrderersValue = []*grpcconn.ConnectionConfig{{Address: "orderer-1"}}
		}
		return NewCFTBroadcaster(cfg, services, nil)
	}

	tests := []struct {
		name       string
		services   Services
		hasOrderer bool
	}{
		{
			name:       "no orderer configured",
			services:   &fakeCFTServices{},
			hasOrderer: false,
		},
		{
			name:       "client creation fails",
			services:   &fakeCFTServices{shouldFailClient: true, clientError: errors.New("connection refused")},
			hasOrderer: true,
		},
		{
			name:       "broadcast client creation fails",
			services:   &fakeCFTServices{shouldFailStream: true, streamError: errors.New("stream error")},
			hasOrderer: true,
		},
		{
			name:       "broadcast stream creation fails",
			services:   &fakeCFTServices{shouldFailBroadcast: true, broadcastError: errors.New("broadcast error")},
			hasOrderer: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := newBroadcaster(tt.services, tt.hasOrderer)

			for range poolSize {
				_, err := b.getConnection(t.Context())
				require.Error(t, err)
			}

			// Every failed attempt above acquired a semaphore slot. If any
			// leaked, fewer than poolSize slots remain and this Acquire times out.
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			err := b.connSem.Acquire(ctx, poolSize)
			require.NoError(t, err, "connection-creation failure must release its semaphore slot")
			b.connSem.Release(poolSize)
		})
	}
}

// TestCFTBroadcaster_DiscardConnection tests connection cleanup
func TestCFTBroadcaster_DiscardConnection(t *testing.T) {
	t.Parallel()

	t.Run("discards connection and releases semaphore", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		conn, err := b.getConnection(t.Context())
		require.NoError(t, err)

		// Verify semaphore is acquired
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		err = b.connSem.Acquire(ctx, 1)
		require.NoError(t, err)
		b.connSem.Release(1)

		b.discardConnection(conn)

		// After discard, semaphore should be released
		ctx2, cancel2 := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel2()
		err = b.connSem.Acquire(ctx2, 1)
		require.NoError(t, err)
	})

	t.Run("handles nil connection", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		require.NotPanics(t, func() {
			b.discardConnection(nil)
		})
	})

	t.Run("handles connection with nil stream", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		// Acquire semaphore manually
		err := b.connSem.Acquire(t.Context(), 1)
		require.NoError(t, err)

		conn := &Connection{
			Stream: nil,
			Client: &fakeCFTClient{},
		}

		require.NotPanics(t, func() {
			b.discardConnection(conn)
		})
	})

	t.Run("handles connection with nil client", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		// Acquire semaphore manually
		err := b.connSem.Acquire(t.Context(), 1)
		require.NoError(t, err)

		conn := &Connection{
			Stream: &fakeCFTStream{},
			Client: nil,
		}

		require.NotPanics(t, func() {
			b.discardConnection(conn)
		})
	})
}

// TestCFTBroadcaster_ReleaseConnection tests connection pooling
func TestCFTBroadcaster_ReleaseConnection(t *testing.T) {
	t.Parallel()

	t.Run("returns connection to pool", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		conn, err := b.getConnection(t.Context())
		require.NoError(t, err)

		initialPoolSize := len(b.connections)
		b.releaseConnection(conn)

		require.Len(t, b.connections, initialPoolSize+1)
	})

	t.Run("discards when pool full", func(t *testing.T) {
		t.Parallel()
		const poolSize = 2
		cfg := &fake.ConfigService{
			PoolSizeValue:    poolSize,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		// Create connections and fill the pool
		var conns []*Connection
		for range poolSize {
			conn, err := b.getConnection(t.Context())
			require.NoError(t, err)
			conns = append(conns, conn)
		}

		// Release all connections to fill the pool
		for _, conn := range conns {
			b.releaseConnection(conn)
		}

		require.Len(t, b.connections, poolSize, "pool should be full")

		// Create one more connection (this acquires a semaphore slot)
		conn, err := b.getConnection(t.Context())
		require.NoError(t, err)

		// Try to release it - should be discarded because pool is full
		b.releaseConnection(conn)

		// Pool should still be at capacity (not increased)
		require.Len(t, b.connections, poolSize, "pool should still be at capacity")
	})
}

// TestCFTBroadcaster_ConcurrentBroadcasts tests concurrent operations
func TestCFTBroadcaster_ConcurrentBroadcasts(t *testing.T) {
	t.Parallel()

	t.Run("handles concurrent broadcasts", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())

		const numGoroutines = 20
		errChan := make(chan error, numGoroutines)

		for range numGoroutines {
			go func() {
				err := b.Broadcast(t.Context(), &cb.Envelope{})
				errChan <- err
			}()
		}

		for range numGoroutines {
			err := <-errChan
			require.NoError(t, err)
		}
	})

	t.Run("handles concurrent connection acquisition", func(t *testing.T) {
		t.Parallel()
		const poolSize = 4
		cfg := &fake.ConfigService{
			PoolSizeValue:    poolSize,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, nil)

		const numGoroutines = poolSize // Only try to get as many as pool size
		connChan := make(chan *Connection, numGoroutines)
		errChan := make(chan error, numGoroutines)

		// Use a context with timeout to prevent hanging
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		for range numGoroutines {
			go func() {
				conn, err := b.getConnection(ctx)
				if err != nil {
					errChan <- err
					return
				}
				connChan <- conn
				errChan <- nil
			}()
		}

		successCount := 0
		for range numGoroutines {
			err := <-errChan
			if err == nil {
				successCount++
			}
		}

		// All connections should succeed since we only request poolSize
		require.Equal(t, poolSize, successCount)

		// Release all acquired connections
		close(connChan)
		for conn := range connChan {
			b.releaseConnection(conn)
		}
	})
}

// TestCFTBroadcaster_ConnectionLifecycle tests full connection lifecycle
func TestCFTBroadcaster_ConnectionLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("connection lifecycle: acquire, use, release, reuse", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     3,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())

		// First broadcast - creates connection
		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
		require.Len(t, b.connections, 1, "connection should be pooled")

		// Second broadcast - reuses connection
		err = b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
		require.Len(t, b.connections, 1, "should still have one pooled connection")

		// Third broadcast - still reuses
		err = b.Broadcast(t.Context(), &cb.Envelope{})
		require.NoError(t, err)
		require.Len(t, b.connections, 1, "should still have one pooled connection")
	})

	t.Run("connection lifecycle: acquire, fail, discard", func(t *testing.T) {
		t.Parallel()
		cfg := &fake.ConfigService{
			PoolSizeValue:    4,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{shouldFailClient: true}, nil)

		// Broadcast should fail after exhausting retries
		// All connection attempts will fail
		err := b.Broadcast(t.Context(), &cb.Envelope{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to send transaction to orderer")
		require.Empty(t, b.connections, "no connections should be pooled after all failures")
	})
}

func TestCFTBroadcast_BrokenConnectionReportsReconnecting(t *testing.T) {
	t.Parallel()
	cfg := &fake.ConfigService{
		PoolSizeValue:    1,
		RetriesValue:     2,
		NetworkNameValue: "test-network",
		OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
	}
	connState, rec := connstatetest.NewMetrics()
	m := newTestMetrics()
	m.ConnState = connState
	b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, m)

	require.NoError(t, b.Broadcast(t.Context(), &cb.Envelope{}))
	require.Equal(t, []connstate.State{connstate.Connected, connstate.Connected}, rec.States("orderer-1"))

	// Break the pooled connection: the next broadcast discards it, reports the
	// orderer reconnecting, and succeeds on a fresh connection.
	conn := <-b.connections
	conn.Stream = &fakeCFTStream{sendErr: errors.New("orderer went away")}
	b.connections <- conn

	require.NoError(t, b.Broadcast(t.Context(), &cb.Envelope{}))
	require.Equal(t, []connstate.State{
		connstate.Connected, connstate.Connected, // first broadcast: connect, success
		connstate.Reconnecting,                   // broken pooled connection discarded
		connstate.Connected, connstate.Connected, // retry: connect, success
	}, rec.States("orderer-1"))
}

// With every pooled connection in use, getConnection and Broadcast stop when ctx
// ends and return an error wrapping ctx's error instead of waiting on.
func TestCFTBroadcaster_FullPoolStopsOnCtx(t *testing.T) {
	t.Parallel()

	newFullPool := func(t *testing.T) *CFTBroadcaster {
		t.Helper()
		cfg := &fake.ConfigService{
			PoolSizeValue:    1,
			RetriesValue:     2,
			NetworkNameValue: "test-network",
			OrderersValue:    []*grpcconn.ConnectionConfig{{Address: "orderer-1"}},
		}
		b := NewCFTBroadcaster(cfg, &fakeCFTServices{}, newTestMetrics())
		// hold the only connection the pool allows
		_, err := b.getConnection(t.Context())
		require.NoError(t, err)
		return b
	}
	// returns runs f and fails the test if f does not return within a few seconds.
	returns := func(t *testing.T, f func() error) error {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- f() }()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			require.FailNow(t, "did not return after ctx ended")
			return nil
		}
	}

	t.Run("getConnection", func(t *testing.T) {
		t.Parallel()
		b := newFullPool(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := returns(t, func() error { _, err := b.getConnection(ctx); return err })
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("Broadcast", func(t *testing.T) {
		t.Parallel()
		b := newFullPool(t)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		err := returns(t, func() error { return b.Broadcast(ctx, &cb.Envelope{}) })
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
