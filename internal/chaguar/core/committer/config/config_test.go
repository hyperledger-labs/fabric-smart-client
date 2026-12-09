/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"crypto/tls"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/committer/config/mock"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

func TestNewNotificationServiceConfig(t *testing.T) {
	t.Parallel()
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(key string, rawVal any) error {
			if key == "notificationService" {
				if cfg, ok := rawVal.(**config.Config); ok {
					(*cfg).Endpoints = []grpcconn.ConnectionConfig{{Address: "test-address"}}
					(*cfg).RequestTimeout = 10 * time.Second
				}
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		require.Len(t, cfg.Endpoints, 1)
		require.Equal(t, "test-address", cfg.Endpoints[0].Address)
		require.Equal(t, 10*time.Second, cfg.RequestTimeout)
	})

	t.Run("default timeout", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyReturns(nil)

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		require.Equal(t, config.DefaultRequestTimeout, cfg.RequestTimeout)
	})

	t.Run("finality defaults when unset", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyReturns(nil)

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.Equal(t, config.DefaultHandlerTimeout, cfg.HandlerTimeout)
		require.Equal(t, config.DefaultHandlerWorkers, cfg.HandlerWorkers)
		require.Equal(t, config.DefaultHandlerQueueSize, cfg.HandlerQueueSize)
		require.Equal(t, config.DefaultListenerTTL, cfg.ListenerTTL)
		require.Equal(t, config.DefaultSweepInterval, cfg.SweepInterval)
	})

	t.Run("explicit zero listenerTTL overrides default to disable expiry", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(_ string, rawVal any) error {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).ListenerTTL = 0
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.Zero(t, cfg.ListenerTTL, "an explicit zero must override the default, not be treated as unset")
	})

	t.Run("explicit zero requestTimeout is kept for the committer default", func(t *testing.T) {
		t.Parallel()
		backend, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("notificationService:\n  requestTimeout: 0\n"))
		require.NoError(t, err)

		cfg, err := config.NewNotificationServiceConfig(backend)
		require.NoError(t, err)
		require.Zero(t, cfg.RequestTimeout, "zero asks the committer to apply its own timeout and must not be replaced")
	})

	t.Run("explicit zero handler and interval settings fall back to defaults", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(_ string, rawVal any) error {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).HandlerTimeout = 0
				(*cfg).HandlerWorkers = 0
				(*cfg).HandlerQueueSize = 0
				(*cfg).SweepInterval = 0
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.Equal(t, config.DefaultHandlerTimeout, cfg.HandlerTimeout, "unlike ListenerTTL, zero has no special meaning here")
		require.Equal(t, config.DefaultSweepInterval, cfg.SweepInterval, "unlike ListenerTTL, zero has no special meaning here")
		// Zero workers would mean nothing ever drains the queue, so no callback would
		// ever run: that cannot be a usable "disabled".
		require.Equal(t, config.DefaultHandlerWorkers, cfg.HandlerWorkers, "a zero handler limit would deliver nothing")
		require.Equal(t, config.DefaultHandlerQueueSize, cfg.HandlerQueueSize, "a zero-capacity queue would drop every burst")
	})

	t.Run("negative handlerWorkers falls back to default", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(_ string, rawVal any) error {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).HandlerWorkers = -1
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.Equal(t, config.DefaultHandlerWorkers, cfg.HandlerWorkers)
	})

	t.Run("negative handlerQueueSize falls back to default", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(_ string, rawVal any) error {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).HandlerQueueSize = -1
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		// make() panics on a negative buffer size, so this must never reach the
		// manager's constructor.
		require.Equal(t, config.DefaultHandlerQueueSize, cfg.HandlerQueueSize)
	})

	t.Run("configured finality durations are preserved", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(_ string, rawVal any) error {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).HandlerTimeout = 7 * time.Second
				(*cfg).HandlerWorkers = 4
				(*cfg).HandlerQueueSize = 64
				(*cfg).ListenerTTL = 3 * time.Minute
				(*cfg).SweepInterval = 45 * time.Second
			}
			return nil
		}

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.Equal(t, 7*time.Second, cfg.HandlerTimeout)
		require.Equal(t, 4, cfg.HandlerWorkers)
		require.Equal(t, 64, cfg.HandlerQueueSize)
		require.Equal(t, 3*time.Minute, cfg.ListenerTTL)
		require.Equal(t, 45*time.Second, cfg.SweepInterval)
	})

	t.Run("error unmarshal", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyReturns(errors.New("unmarshal-error"))

		cfg, err := config.NewNotificationServiceConfig(fakeConfigService)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unmarshal-error")
		require.NotNil(t, cfg)
	})
}

func TestDefaultConfig(t *testing.T) {
	t.Parallel()
	cfg := config.DefaultConfig()
	require.Equal(t, config.DefaultRequestTimeout, cfg.RequestTimeout)
	require.Equal(t, config.DefaultHandlerTimeout, cfg.HandlerTimeout)
	require.Equal(t, config.DefaultHandlerWorkers, cfg.HandlerWorkers)
	require.Equal(t, config.DefaultHandlerQueueSize, cfg.HandlerQueueSize)
	require.Equal(t, config.DefaultListenerTTL, cfg.ListenerTTL)
	require.Equal(t, config.DefaultSweepInterval, cfg.SweepInterval)
}

func TestNewQueryServiceConfig(t *testing.T) {
	t.Parallel()
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyStub = func(key string, rawVal any) error {
			if key == "queryService" {
				if cfg, ok := rawVal.(**config.Config); ok {
					(*cfg).Endpoints = []grpcconn.ConnectionConfig{{Address: "test-address"}}
					(*cfg).RequestTimeout = 10 * time.Second
				}
			}
			return nil
		}

		cfg, err := config.NewQueryServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		require.Len(t, cfg.Endpoints, 1)
		require.Equal(t, "test-address", cfg.Endpoints[0].Address)
		require.Equal(t, 10*time.Second, cfg.RequestTimeout)
	})

	t.Run("default timeout", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyReturns(nil)

		cfg, err := config.NewQueryServiceConfig(fakeConfigService)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		require.Equal(t, config.DefaultRequestTimeout, cfg.RequestTimeout)
	})

	for _, v := range []string{"0", "0s", "-1s"} {
		t.Run("non-positive timeout "+v+" falls back to default", func(t *testing.T) {
			t.Parallel()
			backend, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("queryService:\n  requestTimeout: " + v + "\n"))
			require.NoError(t, err)

			cfg, err := config.NewQueryServiceConfig(backend)
			require.NoError(t, err)
			require.Equal(t, config.DefaultRequestTimeout, cfg.RequestTimeout)
		})
	}

	t.Run("error unmarshal", func(t *testing.T) {
		t.Parallel()
		fakeConfigService := &mock.ServiceBackend{}
		fakeConfigService.UnmarshalKeyReturns(errors.New("unmarshal-error"))

		cfg, err := config.NewQueryServiceConfig(fakeConfigService)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unmarshal-error")
		require.NotNil(t, cfg)
	})
}

func TestQueryServiceConfigCarriesMessageSize(t *testing.T) {
	t.Parallel()

	fakeConfigService := &mock.ServiceBackend{}
	fakeConfigService.UnmarshalKeyStub = func(key string, rawVal any) error {
		if key == "queryService" {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).Endpoints = []grpcconn.ConnectionConfig{{
					Address:        "test-address",
					MaxRecvMsgSize: 200 * 1024 * 1024,
				}}
			}
		}
		return nil
	}

	cfg, err := config.NewQueryServiceConfig(fakeConfigService)
	require.NoError(t, err)
	require.Len(t, cfg.Endpoints, 1)
	require.Equal(t, 200*1024*1024, cfg.Endpoints[0].MaxRecvMsgSize)
}

// TestEndpointTLSDefaultsToTLS13 covers a deployment that configures no TLS version for a
// committer endpoint: the shared tlsconfig package leaves that as 1.2-1.3, but fabric-x
// requires 1.3, so the fabric-x config layer must raise the floor by itself rather than
// silently negotiating down to 1.2.
func TestEndpointTLSDefaultsToTLS13(t *testing.T) {
	t.Parallel()

	fakeConfigService := &mock.ServiceBackend{}
	fakeConfigService.UnmarshalKeyStub = func(key string, rawVal any) error {
		if key == "queryService" {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).Endpoints = []grpcconn.ConnectionConfig{{Address: "test-address"}}
			}
		}
		return nil
	}

	cfg, err := config.NewQueryServiceConfig(fakeConfigService)
	require.NoError(t, err)
	require.Len(t, cfg.Endpoints, 1)
	require.Equal(t, uint16(tls.VersionTLS13), cfg.Endpoints[0].TLS.MinVersion)
}

// TestEndpointTLSHonorsExplicitMinVersion covers the opposite case: a deployment that does
// configure a minVersion must get exactly that value, not the fabric-x default.
func TestEndpointTLSHonorsExplicitMinVersion(t *testing.T) {
	t.Parallel()

	fakeConfigService := &mock.ServiceBackend{}
	fakeConfigService.UnmarshalKeyStub = func(key string, rawVal any) error {
		if key == "queryService" {
			if cfg, ok := rawVal.(**config.Config); ok {
				(*cfg).Endpoints = []grpcconn.ConnectionConfig{{Address: "test-address"}}
			}
		}
		return nil
	}
	fakeConfigService.RawSubtreeStub = func(key string) (map[string]any, bool) {
		if key == "tls" {
			return map[string]any{"minVersion": uint16(tls.VersionTLS12)}, true
		}
		return nil, false
	}

	cfg, err := config.NewQueryServiceConfig(fakeConfigService)
	require.NoError(t, err)
	require.Len(t, cfg.Endpoints, 1)
	require.Equal(t, uint16(tls.VersionTLS12), cfg.Endpoints[0].TLS.MinVersion)
}

func TestKeepAlive(t *testing.T) {
	t.Parallel()
	for _, service := range []string{"notificationService", "queryService"} {
		load := func(t *testing.T, raw string) *config.Config {
			t.Helper()
			backend, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(service + ":\n" + raw))
			require.NoError(t, err)
			var cfg *config.Config
			if service == "notificationService" {
				cfg, err = config.NewNotificationServiceConfig(backend)
			} else {
				cfg, err = config.NewQueryServiceConfig(backend)
			}
			require.NoError(t, err)
			return cfg
		}

		t.Run(service+" reads keepalive", func(t *testing.T) {
			t.Parallel()
			cfg := load(t, "  keepalive:\n    time: 60s\n    timeout: 10s\n    permit-without-stream: true\n")
			require.Equal(t, &grpcconn.ClientKeepAliveConfig{Time: time.Minute, Timeout: 10 * time.Second, PermitWithoutStream: true}, cfg.KeepAlive)
		})
		t.Run(service+" without keepalive sends no pings", func(t *testing.T) {
			t.Parallel()
			require.Nil(t, load(t, "  requestTimeout: 5s\n").KeepAlive)
		})
		// gRPC would raise a zero time to a 10 s ping interval, which the committer rejects.
		for _, v := range []string{"0", "0s", "-1s"} {
			t.Run(service+" keepalive time "+v+" sends no pings", func(t *testing.T) {
				t.Parallel()
				require.Nil(t, load(t, "  keepalive:\n    time: "+v+"\n    timeout: 10s\n").KeepAlive)
			})
		}
	}
}
