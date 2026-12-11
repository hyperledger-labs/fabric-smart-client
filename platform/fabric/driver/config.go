/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// PeerFunctionType defines classes of peers providing a specific functionality
type PeerFunctionType int

const (
	// PeerForAnything defines the class of peers that can be used for any function
	PeerForAnything PeerFunctionType = iota
	// PeerForDelivery defines the class of peers to be used for delivery
	PeerForDelivery
	// PeerForDiscovery defines the class of peers to be used for discovery
	PeerForDiscovery
	// PeerForFinality defines the class of peers to be used for finality
	PeerForFinality
	// PeerForQuery defines the class of peers to be used for query
	PeerForQuery
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/channel_config.go -fake-name ChannelConfig . ChannelConfig

type ChannelConfig interface {
	ID() string
	FinalityWaitTimeout() time.Duration
	FinalityEventQueueWorkers() int
	CommitterPollingTimeout() time.Duration
	CommitterFinalityNumRetries() int
	CommitterFinalityUnknownTXTimeout() time.Duration
	CommitterWaitForEventTimeout() time.Duration
	DeliveryBufferSize() int
	// DeliverySleepAfterFailure returns the initial bound of the backoff that
	// spaces reconnects to a delivery peer whose stream failed before handing off
	// a new block or staying open this long.
	DeliverySleepAfterFailure() time.Duration
	CommitParallelism() int
	GetNumRetries() uint
	GetRetrySleep() time.Duration
	// DiscoveryDefaultTTL returns how long a discovery result stays cached: the
	// channel's discovery timeout, or 5 minutes if it is unset.
	DiscoveryDefaultTTL() time.Duration
	DiscoveryTimeout() time.Duration
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/config_service.go -fake-name ConfigService . ConfigService

type ConfigService interface {
	// GetString returns the value associated with the key as a string
	GetString(key string) string
	// GetInt returns the value associated with the key as an integer
	GetInt(key string) int
	// GetDuration returns the value associated with the key as a duration.
	GetDuration(key string) time.Duration
	// IsSet checks to see if the key has been set in any of the data locations
	IsSet(key string) bool
	// UnmarshalKey takes a single key and unmarshals it into a Struct.
	UnmarshalKey(key string, rawVal any) error
	// TranslatePath translates the passed path relative to the config path
	TranslatePath(path string) string
	// RawSubtree returns the raw map at the given key, and reports whether the key names a
	// subtree. The map holds every key of the subtree as configured, including keys no
	// struct field decodes.
	RawSubtree(key string) (map[string]any, bool)
	// RawSubtrees returns the raw maps at the given key when it holds an array of maps, as
	// orderers and peers do. Array elements have no addressable key of their own.
	RawSubtrees(key string) []map[string]any
	NetworkName() string
	DriverName() string
	DefaultChannel() string
	// Channel returns the configuration of the named channel, or nil if the network does not
	// declare it.
	Channel(name string) ChannelConfig
	ChannelIDs() []string
	Orderers() []*grpcconn.ConnectionConfig
	SetConfigOrderers([]*grpcconn.ConnectionConfig) error
	PickOrderer() *grpcconn.ConnectionConfig
	BroadcastNumRetries() int
	BroadcastRetryInterval() time.Duration
	OrdererConnectionPoolSize() int
	PickPeer(funcType PeerFunctionType) *grpcconn.ConnectionConfig
	// ReportFailure marks the peer or orderer at address as failed so that PickPeer and
	// PickOrderer avoid it for a cooldown period.
	ReportFailure(address string)
	IsChannelQuiet(name string) bool
	VaultPersistenceName() vstore.PersistenceName
	VaultTXStoreCacheSize() int
	ClientConnTimeout() time.Duration
	ClientKeepAliveConfig() *grpcconn.ClientKeepAliveConfig
	// NetworkClientTLS returns the resolved client-side TLS every connection this network
	// dials inherits from. Trust anchors discovered from a channel's MSPs are appended to a
	// copy of its ServerRootCAs; they augment the configured pool rather than replacing it.
	NetworkClientTLS() grpcconn.SecureOptions
}
