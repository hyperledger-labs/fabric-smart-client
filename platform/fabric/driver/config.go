/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"time"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/channel_config.go -fake-name ChannelConfig . ChannelConfig

// ChannelConfig is the configuration of one channel of a network.
//
// Implemented by FSC only; methods may be added in minor releases.
type ChannelConfig interface {
	// ID returns the name of the channel.
	ID() string
	// FinalityWaitTimeout returns how long a finality check against the network's
	// peers waits for the transaction's event.
	FinalityWaitTimeout() time.Duration
	// FinalityEventQueueWorkers returns how many workers deliver finality events to
	// listeners.
	FinalityEventQueueWorkers() int
	// CommitterPollingTimeout returns how often the committer rechecks the vault
	// while it waits for a transaction's finality event.
	CommitterPollingTimeout() time.Duration
	// CommitterFinalityNumRetries returns how many times the committer checks the
	// status of a transaction the vault holds as Busy before it waits for the
	// transaction's finality event. For a transaction the vault does not know,
	// the committer asks a peer instead.
	CommitterFinalityNumRetries() int
	// CommitterFinalityUnknownTXTimeout returns how long the committer waits
	// between those status checks.
	CommitterFinalityUnknownTXTimeout() time.Duration
	// CommitterWaitForEventTimeout returns how long the committer waits for a
	// transaction's finality event.
	CommitterWaitForEventTimeout() time.Duration
	// DeliveryBufferSize returns how many delivered blocks may queue for
	// processing.
	DeliveryBufferSize() int
	// DeliverySleepAfterFailure returns the initial bound of the backoff that
	// spaces reconnects to a delivery peer whose stream failed before handing off
	// a new block or staying open this long.
	DeliverySleepAfterFailure() time.Duration
	// CommitParallelism returns how many groups of a block's transactions the
	// committer commits in parallel.
	CommitParallelism() int
	// GetNumRetries returns how many times a chaincode invocation is attempted by
	// default; see [ChaincodeInvocation.WithNumRetries].
	GetNumRetries() uint
	// GetRetrySleep returns the default wait between attempts of a chaincode
	// invocation; see [ChaincodeInvocation.WithRetrySleep].
	GetRetrySleep() time.Duration
	// DiscoveryDefaultTTL returns how long a discovery result stays cached: the
	// channel's discovery.ttl, or 5 minutes if it is unset or not positive.
	DiscoveryDefaultTTL() time.Duration
	// DiscoveryTimeout returns how long a discovery query may take, and how long
	// discovery waits for the channel configuration: the channel's
	// discovery.timeout, or 20 seconds if it is unset. It does not affect how long
	// results stay cached.
	DiscoveryTimeout() time.Duration
}

// ConfigService is the configuration of one Fabric network: its keys, its
// channels and the names its services are stored under.
//
// Implemented by FSC only; methods may be added in minor releases.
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
	// NetworkName returns the name of the network.
	NetworkName() string
	// DriverName returns the name of the driver that serves the network.
	DriverName() string
	// DefaultChannel returns the name of the network's default channel.
	DefaultChannel() string
	// Channel returns the configuration of the named channel, or nil if the network does not
	// declare it.
	Channel(name string) ChannelConfig
	// ChannelIDs returns the names of the channels the network declares, in no
	// particular order.
	ChannelIDs() []string
	// VaultPersistenceName returns the name of the persistence that backs the
	// network's vault; an empty name selects the default persistence.
	VaultPersistenceName() vstore.PersistenceName
}
