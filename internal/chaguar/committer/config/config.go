/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"crypto/tls"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// DefaultRequestTimeout is the default timeout for gRPC requests.
const DefaultRequestTimeout = 30 * time.Second

// DefaultHandlerTimeout is the deadline set on the context handed to a single
// finality listener OnStatus callback. It is advisory: nothing can stop a running
// callback, so a listener that ignores cancellation occupies its worker for as long
// as it runs -- see DefaultHandlerWorkers.
const DefaultHandlerTimeout = 5 * time.Second

// DefaultHandlerWorkers is how many finality listener OnStatus callbacks may run
// concurrently. A callback that blocks forever occupies one worker for good, bounding a
// misbehaving listener's cost to throughput rather than unbounded goroutine growth --
// which is why OnStatus must observe its context and return promptly. It is a
// concurrency limit, not a rate limit: far larger batches are still delivered in full.
const DefaultHandlerWorkers = 16

// DefaultHandlerQueueSize is how many pending OnStatus invocations may be buffered while
// every worker is busy; it matches the Fabric committer's event queue
// (internal/fabric/committer/finality.go). One response can carry far more
// transactions than there are workers, and without a buffer the surplus would wait for a
// sweep even with healthy listeners.
const DefaultHandlerQueueSize = 1000

// DefaultListenerTTL bounds how long a finality listener may wait locally for
// a notification that may never arrive before being settled with Unknown. It
// is deliberately much longer than RequestTimeout: that timeout is documented
// non-strict ("it is possible to receive notifications after the timeout has
// passed", see notify.proto), so the remote must be given ample room to
// answer before the listener gives up locally. Local expiry is a backstop
// against silence, not a competitor to the remote deadline.
const DefaultListenerTTL = 2 * time.Minute

// DefaultSweepInterval is how often expired finality listener entries are
// collected. An entry's worst-case lifetime is ListenerTTL + SweepInterval.
const DefaultSweepInterval = 30 * time.Second

// DefaultConfig returns a Config with every field set to its documented
// default. Use it where no ServiceBackend is available (e.g. a caller that
// never resolves configuration for a real network) but a fully-defaulted
// Config is still required.
func DefaultConfig() Config {
	return Config{
		RequestTimeout:   DefaultRequestTimeout,
		HandlerTimeout:   DefaultHandlerTimeout,
		HandlerWorkers:   DefaultHandlerWorkers,
		HandlerQueueSize: DefaultHandlerQueueSize,
		ListenerTTL:      DefaultListenerTTL,
		SweepInterval:    DefaultSweepInterval,
	}
}

// Config holds the configuration for the gRPC client.
type Config struct {
	// Endpoints is a list of gRPC endpoints to connect to, in order of preference. Each
	// gets its own connection, and the first one that is not failing is used; see
	// ClientProvider.
	//
	// It is the shared ConnectionConfig rather than a Chaguar type of its own: address,
	// connection timeout, resolved TLS and message size are the same four things a Fabric
	// peer or orderer endpoint configures, under the same yaml keys.
	Endpoints []grpcconn.ConnectionConfig `yaml:"endpoints,omitempty"`
	// RequestTimeout is the timeout for gRPC requests. For the query service it is the
	// deadline of each attempt of a query (a query that fails with Unavailable is retried
	// once), and a non-positive value falls back to DefaultRequestTimeout.
	// For the notification service it is sent to the committer as the subscription timeout,
	// where a non-positive value selects the committer's own (maximum) timeout.
	RequestTimeout time.Duration `yaml:"requestTimeout,omitempty"`
	// HandlerTimeout is the deadline set on the context handed to a single
	// finality listener OnStatus callback. Only meaningful for the notification
	// service. A value of zero falls back to DefaultHandlerTimeout.
	HandlerTimeout time.Duration `yaml:"handlerTimeout,omitempty"`
	// HandlerWorkers is how many finality listener OnStatus callbacks may run
	// concurrently. Only meaningful for the notification service. A value of zero
	// falls back to DefaultHandlerWorkers. Raise it when a deployment has
	// legitimately slow listeners; see DefaultHandlerWorkers for what happens when
	// every worker is occupied.
	HandlerWorkers int `yaml:"handlerWorkers,omitempty"`
	// HandlerQueueSize is how many pending OnStatus invocations may be buffered
	// while every worker is busy. Only meaningful for the notification
	// service. A value of zero falls back to DefaultHandlerQueueSize.
	HandlerQueueSize int `yaml:"handlerQueueSize,omitempty"`
	// ListenerTTL bounds how long a finality listener may wait locally for a
	// notification before being settled with Unknown. Only meaningful for the
	// notification service. Explicitly setting it to zero disables local expiry;
	// leaving it unset falls back to DefaultListenerTTL.
	ListenerTTL time.Duration `yaml:"listenerTTL,omitempty"`
	// SweepInterval is how often expired finality listener entries are
	// collected. Only meaningful for the notification service. A value of zero
	// falls back to DefaultSweepInterval.
	SweepInterval time.Duration `yaml:"sweepInterval,omitempty"`
	// KeepAlive is the gRPC client keepalive of every endpoint: the client pings the
	// committer after KeepAlive.Time without activity and closes the connection when no
	// reply arrives within KeepAlive.Timeout, which detects a connection cut without a
	// reset. It is nil, and no ping is sent, unless KeepAlive.Time is positive. The
	// committer rejects pings more often than its enforcement policy allows (60 s by
	// default), so Time must not be below that.
	KeepAlive *grpcconn.ClientKeepAliveConfig `yaml:"keepalive,omitempty"`
}

// normalizeKeepAlive clears c.KeepAlive unless its Time is positive: gRPC raises a zero
// Time to a 10 s ping interval, which the committer rejects.
func (c *Config) normalizeKeepAlive() {
	if c.KeepAlive != nil && c.KeepAlive.Time <= 0 {
		c.KeepAlive = nil
	}
}

// ServiceBackend defines the interface for retrieving configuration values. It is satisfied
// by a Fabric network's config service, which is why it can resolve TLS: the accessors below
// are exactly tlsconfig.ConfigSource plus UnmarshalKey.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/service_backend.go --fake-name ServiceBackend . ServiceBackend
type ServiceBackend interface {
	// UnmarshalKey takes a single key and unmarshal it into a struct.
	UnmarshalKey(key string, rawVal any) error
	// RawSubtree returns the raw map at the given key, and whether it names a subtree.
	RawSubtree(key string) (map[string]any, bool)
	// RawSubtrees returns the raw maps at the given key when it holds an array of maps.
	RawSubtrees(key string) []map[string]any
	// IsSet reports whether the key is present, leaf or subtree.
	IsSet(key string) bool
	// TranslatePath resolves a configured path relative to the configuration file.
	TranslatePath(path string) string
}

// resolveEndpointTLS resolves each endpoint's client-side TLS, inheriting per field from the
// network's tls block. Chaguar committer services require TLS 1.3, so a deployment that
// configures no minVersion gets 1.3 here rather than the shared 1.2 floor other gRPC clients
// fall back to.
func resolveEndpointTLS(backend ServiceBackend, key string, endpoints []grpcconn.ConnectionConfig) error {
	resolved, err := tlsconfig.ResolveEndpointClients(backend, "tls", key+".endpoints", len(endpoints))
	if err != nil {
		return err
	}
	for i := range endpoints {
		if resolved[i].MinVersion == 0 {
			resolved[i].MinVersion = tls.VersionTLS13
		}
		endpoints[i].TLS = resolved[i]
	}
	return nil
}

// NewNotificationServiceConfig creates a new Config instance by unmarshaling the "notificationService" key
// from the provided ServiceBackend. It returns an error if the unmarshaling fails.
//
// The returned Config is fully resolved: HandlerTimeout, HandlerWorkers,
// HandlerQueueSize, ListenerTTL and SweepInterval are pre-seeded with their
// defaults before unmarshaling, so a deployment that omits them keeps today's
// behavior. All of them except ListenerTTL also fall back to their defaults if
// explicitly set to zero -- unlike ListenerTTL, they have no "zero disables it"
// meaning, and a zero value would otherwise hand every listener an already-expired
// context or a pool that can never run anything. Callers can use every field
// as-is, with no further nil or zero-value handling.
func NewNotificationServiceConfig(backend ServiceBackend) (*Config, error) {
	defaults := DefaultConfig()
	config := &defaults

	err := backend.UnmarshalKey("notificationService", &config)
	if err != nil {
		return config, errors.Wrap(err, "unmarshal notificationService")
	}
	if err := resolveEndpointTLS(backend, "notificationService", config.Endpoints); err != nil {
		return config, err
	}
	config.normalizeKeepAlive()

	if config.HandlerTimeout <= 0 {
		config.HandlerTimeout = DefaultHandlerTimeout
	}
	if config.HandlerWorkers <= 0 {
		config.HandlerWorkers = DefaultHandlerWorkers
	}
	if config.HandlerQueueSize <= 0 {
		config.HandlerQueueSize = DefaultHandlerQueueSize
	}
	if config.SweepInterval <= 0 {
		config.SweepInterval = DefaultSweepInterval
	}

	return config, nil
}

// NewQueryServiceConfig creates a new Config instance by unmarshaling the "queryService" key
// from the provided ServiceBackend. It returns an error if the unmarshaling fails.
//
// RequestTimeout falls back to DefaultRequestTimeout when unset, zero or negative: it is
// the deadline of every query, so a non-positive value would fail each one immediately.
func NewQueryServiceConfig(backend ServiceBackend) (*Config, error) {
	config := &Config{}

	err := backend.UnmarshalKey("queryService", &config)
	if err != nil {
		return config, errors.Wrap(err, "unmarshal queryService")
	}
	if err := resolveEndpointTLS(backend, "queryService", config.Endpoints); err != nil {
		return config, err
	}
	config.normalizeKeepAlive()

	if config.RequestTimeout <= 0 {
		config.RequestTimeout = DefaultRequestTimeout
	}

	return config, nil
}
