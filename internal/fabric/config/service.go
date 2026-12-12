/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"cmp"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

const (
	defaultMSPCacheSize               = 3
	defaultBroadcastNumRetries        = 3
	defaultBroadcastRetryInterval     = 500 * time.Millisecond
	defaultOrderingConnectionPoolSize = 10
	defaultCacheSize                  = 100
	defaultConnectionTimeout          = 10 * time.Second

	endpointCooldown = 30 * time.Second
)

var logger = logging.MustGetLogger()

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

var funcTypeMap = map[string]PeerFunctionType{
	"":          PeerForAnything,
	"delivery":  PeerForDelivery,
	"discovery": PeerForDiscovery,
	"finality":  PeerForFinality,
	"query":     PeerForQuery,
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../mock/config_service.go -fake-name ConfigService . Network

// Network is the configuration of a Fabric network as FSC's own components read it: the
// driver.ConfigService applications see, plus the orderers and peers to connect to, how to
// pick and retry them, the client connection settings and the cache sizes.
type Network interface {
	driver.ConfigService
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
	VaultTXStoreCacheSize() int
	ClientConnTimeout() time.Duration
	ClientKeepAliveConfig() *grpcconn.ClientKeepAliveConfig
	// NetworkClientTLS returns the resolved client-side TLS every connection this network
	// dials inherits from. Trust anchors discovered from a channel's MSPs are appended to a
	// copy of its ServerRootCAs; they augment the configured pool rather than replacing it.
	NetworkClientTLS() grpcconn.SecureOptions
}

type Service struct {
	// configService is the node configuration. It is a named field, not an
	// embed, so that every accessor of Service reads under fabric.<network>.
	configService vdriver.ConfigService
	// networkTLS is the resolved client-side TLS of fabric.<network>.tls, the trust anchors
	// and credentials every connection this network dials inherits from.
	networkTLS grpcconn.SecureOptions

	name   string
	driver string
	prefix string

	configuredOrderers int
	// orderersMu guards orderers. SetConfigOrderers replaces the slice rather than writing
	// into it, so a slice Orderers returned stays valid while the caller ranges over it.
	orderersMu       sync.RWMutex
	orderers         []*grpcconn.ConnectionConfig
	peerMapping      map[PeerFunctionType][]*grpcconn.ConnectionConfig
	channels         map[string]*Channel
	defaultChannel   string
	vaultPersistence vstore.PersistenceName

	// mu guards failures, the time each endpoint address was last passed to ReportFailure.
	mu       sync.Mutex
	failures map[string]time.Time
	// now is the clock the failure cooldown is measured against.
	now func() time.Time
}

// NewService creates a new Service instance by reading and translating the
// provided configuration. The function reads orderers, peers and channels
// using UnmarshalKey and performs minimal post-processing such as TLS path
// translation.
func NewService(configService vdriver.ConfigService, name string, defaultConfig bool) (*Service, error) {
	var prefix string
	if configService.IsSet("fabric." + name) {
		prefix = name + "."
	}
	if len(prefix) == 0 && !defaultConfig {
		return nil, errors.Errorf("configuration for [%s] not found", name)
	}
	driverName := configService.GetString(fmt.Sprintf("fabric.%sdriver", prefix))
	if len(driverName) == 0 {
		driverName = fabricpb.Platform
	}
	driverName = fabricpb.CanonicalPlatform(driverName)
	if err := checkSizes(configService, prefix); err != nil {
		return nil, err
	}

	networkTLSKey := fmt.Sprintf("fabric.%stls", prefix)
	if err := checkRemovedNetworkKeys(configService, fmt.Sprintf("fabric.%s", prefix)); err != nil {
		return nil, err
	}
	networkTLS, err := tlsconfig.ResolveClient(configService, networkTLSKey)
	if err != nil {
		return nil, errors.WithMessagef(err, "invalid TLS configuration under %s", networkTLSKey)
	}

	orderers, err := readItems[*grpcconn.ConnectionConfig](configService, prefix, "orderers")
	if err != nil {
		return nil, err
	}
	if err := resolveEndpointTLS(configService, networkTLSKey, prefix, "orderers", orderers); err != nil {
		return nil, err
	}
	peers, err := readItems[*grpcconn.ConnectionConfig](configService, prefix, "peers")
	if err != nil {
		return nil, err
	}
	if err := resolveEndpointTLS(configService, networkTLSKey, prefix, "peers", peers); err != nil {
		return nil, err
	}
	peerMapping := createPeerMap(peers)

	channels, err := readItems[*Channel](configService, prefix, "channels")
	if err != nil {
		return nil, err
	}
	channelMap, defaultChannel, err := createChannelMap(channels)
	if err != nil {
		return nil, errors.WithMessagef(err, "invalid fabric.%schannels", prefix)
	}

	vaultPersistence, err := vstore.GetPersistenceName(configService, fmt.Sprintf("fabric.%svault.persistence", prefix))
	if err != nil {
		return nil, err
	}

	return &Service{
		configService:      configService,
		networkTLS:         networkTLS,
		name:               name,
		driver:             driverName,
		prefix:             prefix,
		configuredOrderers: len(orderers),
		orderers:           orderers,
		peerMapping:        peerMapping,
		channels:           channelMap,
		vaultPersistence:   vaultPersistence,
		failures:           map[string]time.Time{},
		now:                time.Now,
		defaultChannel:     defaultChannel,
	}, nil
}

// NetworkName returns the configured network name supplied to NewService.
func (s *Service) NetworkName() string {
	return s.name
}

// NetworkClientTLS returns the resolved client-side TLS of this network, which every
// connection it dials inherits from. Trust anchors discovered from a channel's MSPs are
// appended to a copy of ServerRootCAs by the caller that discovers them; they augment this
// pool rather than replacing it.
//
// It replaces OrderingTLSEnabled, OrderingTLSClientAuthRequired, TLSEnabled,
// TLSClientAuthRequired, TLSServerHostOverride, TLSClientKeyFile and TLSClientCertFile: seven
// accessors that each read one field of the same block, with the ordering.* pair shadowing
// two of them.
func (s *Service) NetworkClientTLS() grpcconn.SecureOptions {
	return s.networkTLS
}

// DriverName returns the selected driver name, with a configured alias of a platform (see
// fabricpb.RegisterPlatformAlias) replaced by the platform's driver name. When not set in the
// configuration, NewService initializes it to fabricpb.Platform.
func (s *Service) DriverName() string {
	return s.driver
}

// ClientConnTimeout returns how long to wait when establishing a connection to this network,
// read from fabric.<network>.keepalive.connectionTimeout. It defaults to 10s.
func (s *Service) ClientConnTimeout() time.Duration {
	if !s.IsSet("keepalive.connectionTimeout") {
		return defaultConnectionTimeout
	}
	return s.GetDuration("keepalive.connectionTimeout")
}

// ClientKeepAliveConfig returns the gRPC client keepalive parameters read from
// fabric.<network>.keepalive. It returns nil, which disables keepalive pings, when
// keepalive.time is unset or not positive, or the section fails to decode. A zero time
// must not reach grpc.WithKeepaliveParams, which raises it to a 10s ping interval.
func (s *Service) ClientKeepAliveConfig() *grpcconn.ClientKeepAliveConfig {
	if s.GetDuration("keepalive.time") <= 0 {
		return nil
	}
	c := &grpcconn.ClientKeepAliveConfig{}
	if err := s.UnmarshalKey("keepalive", c); err != nil {
		logger.Errorf("failed to unmarshal keepalive config [%s]", err)
		return nil
	}
	return c
}

// Orderers returns the configured orderers followed by those from the channel config. The
// returned slice is never modified; a later SetConfigOrderers does not affect it.
func (s *Service) Orderers() []*grpcconn.ConnectionConfig {
	s.orderersMu.RLock()
	defer s.orderersMu.RUnlock()
	return s.orderers
}

// VaultPersistenceName returns the name of the fsc.persistences block that backs the vault, as
// read from fabric.<network>.vault.persistence by NewService. An empty name selects the default
// persistence.
func (s *Service) VaultPersistenceName() vstore.PersistenceName {
	return s.vaultPersistence
}

func (s *Service) VaultTXStoreCacheSize() int {
	if cacheSize, err := strconv.Atoi(s.GetString("vault.txidstore.cache.size")); err == nil && cacheSize >= 0 {
		return cacheSize
	}
	return defaultCacheSize
}

// DefaultMSP returns the default MSP identifier configured for this
// network (if any).
func (s *Service) DefaultMSP() string {
	return s.GetString("defaultMSP")
}

func (s *Service) MSPs() ([]MSP, error) {
	var confs []MSP
	if err := s.UnmarshalKey("msps", &confs); err != nil {
		return nil, err
	}
	return confs, nil
}

// TranslatePath translates the passed path relative to the path from which the configuration has been loaded
func (s *Service) TranslatePath(path string) string {
	return s.configService.TranslatePath(path)
}

func (s *Service) DefaultChannel() string {
	return s.defaultChannel
}

func (s *Service) ChannelIDs() []string {
	return slices.Collect(maps.Keys(s.channels))
}

// Channel returns the configuration of the named channel, or nil if fabric.<network>.channels
// does not declare it.
func (s *Service) Channel(name string) driver.ChannelConfig {
	// An absent *Channel must not be returned as is: wrapped in the interface it is not nil.
	if c, ok := s.channels[name]; ok {
		return c
	}
	return nil
}

func (s *Service) Resolvers() ([]Resolver, error) {
	var resolvers []Resolver
	if err := s.UnmarshalKey("endpoint.resolvers", &resolvers); err != nil {
		return nil, err
	}
	return resolvers, nil
}

func (s *Service) GetString(key string) string {
	logger.Debugf("Get string [%s]", key)
	return s.configService.GetString("fabric." + s.prefix + key)
}

func (s *Service) GetInt(key string) int {
	return s.configService.GetInt("fabric." + s.prefix + key)
}

func (s *Service) GetDuration(key string) time.Duration {
	return s.configService.GetDuration("fabric." + s.prefix + key)
}

func (s *Service) IsSet(key string) bool {
	return s.configService.IsSet("fabric." + s.prefix + key)
}

func (s *Service) UnmarshalKey(key string, rawVal any) error {
	return s.configService.UnmarshalKey("fabric."+s.prefix+key, rawVal)
}

// RawSubtree returns the raw map at the network-relative key. The prefix
// matters: without it a caller would silently read the unprefixed key and get
// another network's block, or none.
func (s *Service) RawSubtree(key string) (map[string]any, bool) {
	return s.configService.RawSubtree("fabric." + s.prefix + key)
}

// RawSubtrees returns the raw maps at the network-relative key when it holds an array of maps.
// Prefixed for the same reason as [Service.RawSubtree].
func (s *Service) RawSubtrees(key string) []map[string]any {
	return s.configService.RawSubtrees("fabric." + s.prefix + key)
}

// MSPCacheSize returns how many idemix pseudonyms are generated in advance, read from
// fabric.<network>.mspCacheSize. Zero disables the cache. It defaults to 3, also for a value
// that is not a non-negative integer, which NewService rejects.
func (s *Service) MSPCacheSize() int {
	if cacheSize, err := strconv.Atoi(s.GetString("mspCacheSize")); err == nil && cacheSize >= 0 {
		return cacheSize
	}
	return defaultMSPCacheSize
}

func (s *Service) BroadcastNumRetries() int {
	return cmp.Or(s.GetInt("ordering.numRetries"), defaultBroadcastNumRetries)
}

func (s *Service) BroadcastRetryInterval() time.Duration {
	if s.IsSet("ordering.retryInterval") {
		return s.GetDuration("ordering.retryInterval")
	}
	return defaultBroadcastRetryInterval
}

// OrdererConnectionPoolSize returns the size of an orderer connection pool, read from
// fabric.<network>.ordering.connectionPoolSize. CFT keeps one pool for the network; BFT keeps
// one per orderer address. It defaults to 10.
func (s *Service) OrdererConnectionPoolSize() int {
	if s.IsSet("ordering.connectionPoolSize") {
		return s.GetInt("ordering.connectionPoolSize")
	}
	return defaultOrderingConnectionPoolSize
}

// SetConfigOrderers replaces the orderers learned from the channel config, keeping those
// configured for the network in front of them. It is safe to call concurrently with Orderers
// and PickOrderer.
func (s *Service) SetConfigOrderers(orderers []*grpcconn.ConnectionConfig) error {
	s.orderersMu.Lock()
	defer s.orderersMu.Unlock()
	s.orderers = slices.Concat(s.orderers[:s.configuredOrderers], orderers)
	logger.Debugf("New Orderers [%d]", len(s.orderers))

	return nil
}

// PickOrderer returns a random orderer, skipping those in failure cooldown (see
// ReportFailure). It returns nil if no orderer is configured.
func (s *Service) PickOrderer() *grpcconn.ConnectionConfig {
	return s.pick(s.Orderers())
}

// PickPeer returns a random peer serving ft, or any peer if none is configured for ft,
// skipping those in failure cooldown (see ReportFailure). It returns nil if no peer is
// configured.
func (s *Service) PickPeer(ft PeerFunctionType) *grpcconn.ConnectionConfig {
	source, ok := s.peerMapping[ft]
	if !ok {
		source = s.peerMapping[PeerForAnything]
	}
	return s.pick(source)
}

// ReportFailure marks address as failed. For endpointCooldown after the call, PickPeer and
// PickOrderer skip it, unless every candidate is cooling down, in which case any may be
// picked. Safe for concurrent use.
func (s *Service) ReportFailure(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures[address] = s.now()
}

func (s *Service) IsChannelQuiet(name string) bool {
	channel, ok := s.channels[name]
	return ok && channel.Quiet
}

// pick returns a random entry of connections that is not in failure cooldown, falling back
// to any entry when all are. It returns nil for an empty slice.
func (s *Service) pick(connections []*grpcconn.ConnectionConfig) *grpcconn.ConnectionConfig {
	if len(connections) == 0 {
		return nil
	}

	var candidates []*grpcconn.ConnectionConfig
	now := s.now()

	s.mu.Lock()
	for _, conn := range connections {
		// An address never reported maps to the zero time, so it always passes.
		if now.Sub(s.failures[conn.Address]) >= endpointCooldown {
			candidates = append(candidates, conn)
		}
	}
	s.mu.Unlock()

	if len(candidates) == 0 {
		return connections[rand.Intn(len(connections))]
	}

	return candidates[rand.Intn(len(candidates))]
}

// checkSizes rejects size settings the components built from this network cannot work with:
// a negative mspCacheSize panics the idemix identity cache, and a connectionPoolSize below one
// panics the ordering broadcaster or blocks every broadcast. Checking here turns either into a
// startup error that names the key.
func checkSizes(configService vdriver.ConfigService, prefix string) error {
	key := fmt.Sprintf("fabric.%smspCacheSize", prefix)
	if configService.IsSet(key) {
		if v, err := strconv.Atoi(configService.GetString(key)); err != nil || v < 0 {
			return errors.Errorf("invalid %s [%s]: must be a non-negative integer", key, configService.GetString(key))
		}
	}
	key = fmt.Sprintf("fabric.%sordering.connectionPoolSize", prefix)
	if configService.IsSet(key) && configService.GetInt(key) < 1 {
		return errors.Errorf("invalid %s [%s]: must be a positive integer", key, configService.GetString(key))
	}
	return nil
}

func createChannelMap(channels []*Channel) (map[string]*Channel, string, error) {
	channelMap := make(map[string]*Channel, len(channels))
	var defaultChannel string
	for _, channel := range channels {
		if err := channel.Verify(); err != nil {
			return nil, "", err
		}
		channelMap[channel.Name] = channel
		if channel.Default {
			defaultChannel = channel.Name
		}
	}
	return channelMap, defaultChannel, nil
}

// resolveEndpointTLS resolves each endpoint's client-side TLS, inheriting per field from the
// network's tls block.
func resolveEndpointTLS(configService vdriver.ConfigService, networkTLSKey, prefix, key string, endpoints []*grpcconn.ConnectionConfig) error {
	resolved, err := tlsconfig.ResolveEndpointClients(configService, networkTLSKey,
		fmt.Sprintf("fabric.%s%s", prefix, key), len(endpoints))
	if err != nil {
		return err
	}
	for i, cc := range endpoints {
		cc.TLS = resolved[i]
	}
	return nil
}

func createPeerMap(peers []*grpcconn.ConnectionConfig) map[PeerFunctionType][]*grpcconn.ConnectionConfig {
	peerMapping := map[PeerFunctionType][]*grpcconn.ConnectionConfig{}
	for _, peerCC := range peers {
		if funcType, ok := funcTypeMap[strings.ToLower(peerCC.Usage)]; ok {
			peerMapping[funcType] = append(peerMapping[funcType], peerCC)
		} else {
			logger.Warnf("connection usage [%s] not recognized [%v]", peerCC.Usage, peerCC)
		}
	}
	return peerMapping
}

func readItems[T any](configService vdriver.ConfigService, prefix, key string) ([]T, error) {
	var items []T
	if err := configService.UnmarshalKey(fmt.Sprintf("fabric.%s%s", prefix, key), &items); err != nil {
		return nil, err
	}
	return items, nil
}

// The network config service must satisfy Source, or per-network TLS resolution needs an
// adapter. The node configuration would not do: Service prefixes every key
// with fabric.<network>., and the unprefixed accessors would read the wrong block.
var _ tlsconfig.ConfigSource = (*Service)(nil)
