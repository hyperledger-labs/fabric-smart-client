/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/protos"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

func TestNewService_missingConfig(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	m.IsSetReturns(false)
	// when defaultConfig=false and fabric.<name> is not set, error expected
	_, err := config.NewService(m, "mynet", false)
	require.Error(t, err)
}

// NewService must reject a network still carrying ordering.tlsEnabled. This pins the call
// site, not the check: the keys are relative to the network, so the prefix has to be prepended
// by CheckRemovedNetworkKeys — wiring up the node-scoped CheckRemovedKeys here instead compiles
// fine and silently matches nothing.
func TestNewService_rejectsRemovedOrderingTLSKey(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	m.IsSetStub = func(key string) bool {
		// fabric.mynet present, plus the removed key the operator left behind.
		return key == "fabric.mynet" || key == "fabric.mynet.ordering.tlsenabled"
	}

	_, err := config.NewService(m, "mynet", false)
	require.ErrorContains(t, err, "fabric.mynet.ordering.tlsenabled")
	require.ErrorContains(t, err, "has been removed")
	require.ErrorContains(t, err, "fabric.mynet.tls.enabled")
}

func TestNewService_defaultsAndOrderers(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	// simulate fabric.mynet present
	m.IsSetReturnsOnCall(0, true)   // called for fabric.mynet check
	m.GetStringReturnsOnCall(0, "") // fabric.mynetdriver -> default
	m.GetBoolReturns(true)

	// orderers: return a slice with one connection config. Their TLS is resolved from the
	// network block through tlsconfig now, not carried on flat fields.
	orderers := []*grpcconn.ConnectionConfig{{Address: "o:7050"}}
	m.UnmarshalKeyStub = func(key string, rawVal any) error {
		// support both key formats used across tests
		switch key {
		case "fabric.mynet.orderers", "fabric.mynetorderers":
			p, ok := rawVal.(*[]*grpcconn.ConnectionConfig)
			if !ok {
				return nil
			}
			*p = orderers
			return nil
		case "fabric.mynet.peers", "fabric.mynetpeers":
			p, ok := rawVal.(*[]*grpcconn.ConnectionConfig)
			if !ok {
				return nil
			}
			*p = []*grpcconn.ConnectionConfig{{Address: "p:7051", Usage: "query"}}
			return nil
		case "fabric.mynet.channels", "fabric.mynetchannels":
			p, ok := rawVal.(*[]*config.Channel)
			if !ok {
				return nil
			}
			*p = []*config.Channel{{Name: "ch1", Default: true}}
			return nil
		}
		return nil
	}
	m.TranslatePathReturns("TRANSLATED:o.pem")

	svc, err := config.NewService(m, "mynet", false)
	require.NoError(t, err)
	require.Equal(t, "mynet", svc.NetworkName())
	require.Equal(t, driver.GenericDriver, svc.DriverName())
	require.Len(t, svc.Orderers(), 1)
	// The network block is empty in this mock, so the endpoint resolves to TLS off rather
	// than to a translated path.
	require.False(t, svc.Orderers()[0].TLS.UseTLS)
	require.Equal(t, "ch1", svc.DefaultChannel())
}

func TestClientKeepAliveConfig_UnmarshalError(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	m.GetDurationReturns(time.Minute) // keepalive.time is positive
	m.UnmarshalKeyReturnsOnCall(0, errors.New("boom"))

	svc := &config.Service{Configuration: m}
	// should return nil on unmarshal error
	k := svc.ClientKeepAliveConfig()
	require.Nil(t, k)
	require.Equal(t, 1, m.UnmarshalKeyCallCount())
}

func TestVaultAndMSPSettings(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	// fabric prefix empty
	m.GetStringReturnsOnCall(0, "50")         // vault.txidstore.cache.size (string that parses)
	m.GetStringReturnsOnCall(1, "defaultMSP") // defaultMSP
	m.UnmarshalKeyStub = func(key string, rawVal any) error {
		if key == "fabric.msps" {
			p, ok := rawVal.(*[]config.MSP)
			if !ok {
				return nil
			}
			*p = []config.MSP{{ID: "msp1"}}
			return nil
		}
		return nil
	}
	svc := &config.Service{Configuration: m}
	require.Equal(t, 50, svc.VaultTXStoreCacheSize())
	require.Equal(t, "defaultMSP", svc.DefaultMSP())
	msps, err := svc.MSPs()
	require.NoError(t, err)
	require.Len(t, msps, 1)
}

func TestChannelHelpers(t *testing.T) {
	t.Parallel()
	ch := &config.Channel{}
	// default values
	require.Equal(t, 5*time.Minute, ch.DiscoveryDefaultTTLS())
	require.Equal(t, 1, ch.CommitParallelism())
	require.Equal(t, 1*time.Second, ch.CommitterPollingTimeout())
	require.Equal(t, 10*time.Second, ch.DeliverySleepAfterFailure())
	require.Equal(t, 20*time.Second, ch.FinalityWaitTimeout())
	require.Equal(t, 1, ch.FinalityEventQueueWorkers())
	require.Equal(t, 300*time.Second, ch.CommitterWaitForEventTimeout())
	require.Equal(t, 1, ch.DeliveryBufferSize())
	require.Equal(t, 5, ch.CommitRetries())
	require.Equal(t, 10*time.Second, ch.CommitRetrySleep())
	require.Equal(t, 20*time.Second, ch.DiscoveryTimeout())
	require.Equal(t, 3, ch.CommitterFinalityNumRetries())
	require.Equal(t, 100*time.Millisecond, ch.CommitterFinalityUnknownTXTimeout())
	require.Equal(t, time.Minute, ch.FinalityForPartiesWaitTimeout())

	// test PollingTimeout clamping
	require.Equal(t, time.Millisecond, (&config.Channel{Committer: config.Committer{PollingTimeout: -5 * time.Millisecond}}).CommitterPollingTimeout())
	require.Equal(t, time.Millisecond, (&config.Channel{Committer: config.Committer{PollingTimeout: 500 * time.Microsecond}}).CommitterPollingTimeout())

	// ChaincodeConfigs should convert to driver.ChaincodeConfig
	cc := &config.Chaincode{Name: "cc1"}
	c := &config.Channel{Chaincodes: []*config.Chaincode{cc}}
	arr := c.ChaincodeConfigs()
	require.Len(t, arr, 1)
	require.Equal(t, "cc1", arr[0].ID())
}

// CommitRetries must distinguish an explicit zero — commit once, never
// retry — from an absent setting, which takes the default. A plain int field
// could not: the zero value and "unset" would be the same, so configuring no
// retries would silently get five.
func TestCommitRetries(t *testing.T) {
	t.Parallel()

	t.Run("absent takes the default", func(t *testing.T) {
		t.Parallel()
		require.Equal(t, 5, (&config.Channel{}).CommitRetries())
	})

	t.Run("explicit zero disables retrying", func(t *testing.T) {
		t.Parallel()
		zero := 0
		ch := &config.Channel{Committer: config.Committer{Retries: &zero}}
		require.Equal(t, 0, ch.CommitRetries())
	})

	t.Run("explicit value is returned", func(t *testing.T) {
		t.Parallel()
		n := 12
		ch := &config.Channel{Committer: config.Committer{Retries: &n}}
		require.Equal(t, 12, ch.CommitRetries())
	})

	t.Run("negative is clamped to zero, not treated as unbounded", func(t *testing.T) {
		t.Parallel()
		neg := -3
		ch := &config.Channel{Committer: config.Committer{Retries: &neg}}
		require.Equal(t, 0, ch.CommitRetries())
	})
}

// CommitterFinalityUnknownTXTimeout must return its own configured field and
// never Discovery.Timeout. The two are set to different non-zero values below so
// that returning the wrong field cannot pass, and so that neither value can be
// mistaken for the other's default.
func TestCommitterFinalityUnknownTXTimeout(t *testing.T) {
	t.Parallel()

	t.Run("returns the configured value, not the discovery timeout", func(t *testing.T) {
		t.Parallel()
		ch := &config.Channel{}
		ch.Committer.Finality.UnknownTxTimeout = 1 * time.Second
		ch.Discovery.Timeout = 5 * time.Minute

		require.Equal(t, 1*time.Second, ch.CommitterFinalityUnknownTXTimeout())
	})

	t.Run("does not fall back to an unset discovery timeout", func(t *testing.T) {
		t.Parallel()
		ch := &config.Channel{}
		ch.Committer.Finality.UnknownTxTimeout = 1 * time.Second
		// Discovery.Timeout deliberately left unset.

		require.Equal(t, 1*time.Second, ch.CommitterFinalityUnknownTXTimeout())
	})

	t.Run("defaults to 100ms when unset, whatever the discovery timeout", func(t *testing.T) {
		t.Parallel()
		ch := &config.Channel{}
		ch.Discovery.Timeout = 5 * time.Minute

		require.Equal(t, 100*time.Millisecond, ch.CommitterFinalityUnknownTXTimeout())
	})
}

func newServiceWithPeers(t *testing.T, peers []*grpcconn.ConnectionConfig) *config.Service {
	t.Helper()
	m := &mock.Configuration{}
	m.IsSetReturnsOnCall(0, true) // fabric.network present for NewService
	m.GetStringReturnsOnCall(0, "")
	m.GetBoolReturns(true) // TLS enabled
	m.UnmarshalKeyStub = func(key string, rawVal any) error {
		switch key {
		case "fabric.test.peers", "fabric.testpeers":
			p, ok := rawVal.(*[]*grpcconn.ConnectionConfig)
			if !ok {
				return nil
			}
			*p = peers
			return nil
		case "fabric.test.channels", "fabric.testchannels":
			p, ok := rawVal.(*[]*config.Channel)
			if !ok {
				return nil
			}
			*p = []*config.Channel{{Name: "ch1"}}
			return nil
		}
		return nil
	}
	m.TranslatePathReturns("TR")

	svc, err := config.NewService(m, "test", false)
	require.NoError(t, err)

	return svc
}

func TestCreatePeerMapAndPickPeer(t *testing.T) {
	t.Parallel()

	svc := newServiceWithPeers(t, []*grpcconn.ConnectionConfig{
		{Address: "p1", Usage: "query"},
		{Address: "p2", Usage: "delivery"},
	})

	// pick a peer for query — ensure non-nil
	p := svc.PickPeer(driver.PeerForQuery)
	require.NotNil(t, p)

	// No peer declares usage: finality, and PeerForAnything is empty too.
	require.Nil(t, svc.PickPeer(driver.PeerForFinality))
}

func TestPickPeer_SkipsCoolingDown(t *testing.T) {
	t.Parallel()

	svc := newServiceWithPeers(t, []*grpcconn.ConnectionConfig{
		{Address: "A", Usage: "delivery"},
		{Address: "B", Usage: "delivery"},
	})
	svc.ReportFailure("A")
	for range 100 {
		require.Equal(t, "B", svc.PickPeer(driver.PeerForDelivery).Address)
	}
}

func TestPickPeer_AllCoolingFallsBack(t *testing.T) {
	t.Parallel()

	svc := newServiceWithPeers(t, []*grpcconn.ConnectionConfig{
		{Address: "A", Usage: "delivery"},
		{Address: "B", Usage: "delivery"},
	})
	svc.ReportFailure("A")
	svc.ReportFailure("B")
	seen := map[string]bool{}
	for range 100 {
		p := svc.PickPeer(driver.PeerForDelivery)
		require.NotNil(t, p)
		seen[p.Address] = true
	}
	require.True(t, seen["A"] && seen["B"], "fallback must pick from all endpoints")
}

func TestPickPeer_CooldownExpires(t *testing.T) {
	t.Parallel()

	svc := newServiceWithPeers(t, []*grpcconn.ConnectionConfig{
		{Address: "A", Usage: "delivery"},
		{Address: "B", Usage: "delivery"},
	})
	now := time.Now()
	svc.SetNow(func() time.Time { return now })

	svc.ReportFailure("A")
	for range 100 {
		require.Equal(t, "B", svc.PickPeer(driver.PeerForDelivery).Address)
	}

	// Exactly endpointCooldown later, A is eligible again.
	now = now.Add(config.EndpointCooldown)
	seen := map[string]bool{}
	for range 100 {
		seen[svc.PickPeer(driver.PeerForDelivery).Address] = true
	}
	require.True(t, seen["A"], "A must be picked again once its cooldown has expired")
}

func TestPickOrderer_nilAndSetConfigOrderers(t *testing.T) {
	t.Parallel()
	svc := newServiceWithPeers(t, nil)
	// nil case
	require.Nil(t, svc.PickOrderer())

	// set orderers and ensure pick returns one (via SetConfigOrderers)
	newOrderers := []*grpcconn.ConnectionConfig{{Address: "o1"}, {Address: "o2"}}
	require.NoError(t, svc.SetConfigOrderers(newOrderers))
	picked := svc.PickOrderer()
	require.NotNil(t, picked)
}

// A broadcast iterates the slice Orderers returned while a channel config update replaces
// the orderers; the update must not rewrite that slice in place.
func TestSetConfigOrderers_keepsReturnedSliceIntact(t *testing.T) {
	t.Parallel()
	svc := newServiceWithPeers(t, nil)

	require.NoError(t, svc.SetConfigOrderers([]*grpcconn.ConnectionConfig{{Address: "o1"}, {Address: "o2"}}))
	require.NoError(t, svc.SetConfigOrderers([]*grpcconn.ConnectionConfig{{Address: "o1"}, {Address: "o2"}}))
	inFlight := svc.Orderers()

	require.NoError(t, svc.SetConfigOrderers([]*grpcconn.ConnectionConfig{{Address: "o3"}, {Address: "o4"}}))

	require.Equal(t, "o1", inFlight[0].Address)
	require.Equal(t, "o2", inFlight[1].Address)
	require.Equal(t, "o3", svc.Orderers()[0].Address)
}

// Run with -race: the channel config monitor calls SetConfigOrderers while broadcasts read.
func TestSetConfigOrderers_concurrentWithReaders(t *testing.T) {
	t.Parallel()
	svc := newServiceWithPeers(t, nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			assert.NoError(t, svc.SetConfigOrderers([]*grpcconn.ConnectionConfig{{Address: "o1"}, {Address: "o2"}}))
		}
	}()
	for range 100 {
		svc.PickOrderer()
		for _, o := range svc.Orderers() {
			_ = o.Address
		}
	}
	<-done
}

func TestServiceGetters(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}
	// Initialize with some basic setup to avoid NewService errors
	m.IsSetStub = setsAllButRejectedKeys
	m.GetStringReturns("")
	svc, err := config.NewService(m, "mynet", true)
	require.NoError(t, err)

	// Reset mock for subsequent calls to have more control
	m.IsSetReturns(false)
	m.GetBoolReturns(false)
	m.GetStringReturns("")

	// The seven TLS accessors that used to live here — OrderingTLSEnabled,
	// OrderingTLSClientAuthRequired, TLSEnabled, TLSClientAuthRequired,
	// TLSServerHostOverride, TLSClientKeyFile and TLSClientCertFile — are replaced by one
	// resolved value. With an empty network block it resolves to TLS off.
	require.False(t, svc.NetworkClientTLS().UseTLS)

	// Keepalive
	m.IsSetReturns(false)
	require.Equal(t, 10*time.Second, svc.ClientConnTimeout())

	m.IsSetStub = setsAllButRejectedKeys
	m.GetDurationReturns(5 * time.Second)
	require.Equal(t, 5*time.Second, svc.ClientConnTimeout())

	// Vault
	m.GetStringReturns("bad-cache-size")
	require.Equal(t, 100, svc.VaultTXStoreCacheSize())

	// MSP
	m.GetStringReturns("4")
	require.Equal(t, 4, svc.MSPCacheSize())
	m.GetStringReturns("bad")
	require.Equal(t, 3, svc.MSPCacheSize())
	m.GetStringReturns("-1")
	require.Equal(t, 3, svc.MSPCacheSize())

	// Ordering retries
	getIntCallsBefore := m.GetIntCallCount()
	m.GetIntReturnsOnCall(getIntCallsBefore, 5)
	require.Equal(t, 5, svc.BroadcastNumRetries())
	require.Equal(t, "fabric.mynet.ordering.numRetries", m.GetIntArgsForCall(getIntCallsBefore))
	m.GetIntReturnsOnCall(getIntCallsBefore+1, 0)
	require.Equal(t, 3, svc.BroadcastNumRetries())

	m.IsSetStub = setsAllButRejectedKeys
	m.GetDurationReturns(100 * time.Millisecond)
	require.Equal(t, 100*time.Millisecond, svc.BroadcastRetryInterval())
	m.IsSetReturns(false)
	require.Equal(t, 500*time.Millisecond, svc.BroadcastRetryInterval())

	// Orderer connection pool
	m.IsSetReturns(true)
	m.GetIntReturns(20)
	poolCallIndex := m.GetIntCallCount()
	require.Equal(t, 20, svc.OrdererConnectionPoolSize())
	require.Equal(t, "fabric.mynet.ordering.connectionPoolSize", m.GetIntArgsForCall(poolCallIndex))
	m.IsSetReturns(false)
	require.Equal(t, 10, svc.OrdererConnectionPoolSize())
}

func TestService_MoreCases(t *testing.T) {
	t.Parallel()
	m := &mock.Configuration{}

	t.Run("NewService_Errors", func(t *testing.T) {
		t.Parallel()
		m := &mock.Configuration{}
		m.IsSetStub = setsAllButRejectedKeys
		// Error in readItems (orderers)
		m.UnmarshalKeyReturnsOnCall(0, errors.New("orderer-err"))
		_, err := config.NewService(m, "mynet", false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "orderer-err")

		// Error in readItems (peers)
		m.UnmarshalKeyReturnsOnCall(0, nil) // orderers ok
		m.UnmarshalKeyReturnsOnCall(1, errors.New("peer-err"))
		_, err = config.NewService(m, "mynet", false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "peer-err")

		// Error in readItems (channels)
		m.UnmarshalKeyReturnsOnCall(0, nil) // orderers ok
		m.UnmarshalKeyReturnsOnCall(1, nil) // peers ok
		m.UnmarshalKeyReturnsOnCall(2, errors.New("channel-err"))
		_, err = config.NewService(m, "mynet", false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "channel-err")

		// Error in createChannelMap (verify fails)
		m.UnmarshalKeyStub = func(key string, rawVal any) error {
			if key == "fabric.mynet.channels" {
				p := rawVal.(*[]*config.Channel)
				*p = []*config.Channel{{Name: ""}} // invalid name
				return nil
			}
			return nil
		}
		_, err = config.NewService(m, "mynet", false)
		require.Error(t, err)
	})

	t.Run("MSPs_Resolvers", func(t *testing.T) {
		t.Parallel()
		svc := &config.Service{Configuration: m}
		m.UnmarshalKeyReturns(errors.New("unmarshal-err"))
		_, err := svc.MSPs()
		require.Error(t, err)
		_, err = svc.Resolvers()
		require.Error(t, err)

		m.UnmarshalKeyReturns(nil)
		msps, err := svc.MSPs()
		require.NoError(t, err)
		require.Empty(t, msps)
		resolvers, err := svc.Resolvers()
		require.NoError(t, err)
		require.Empty(t, resolvers)
	})

	t.Run("PickPeer_Fallback", func(t *testing.T) {
		t.Parallel()
		m := &mock.Configuration{}
		m.IsSetStub = setsAllButRejectedKeys
		m.UnmarshalKeyStub = func(key string, rawVal any) error {
			if key == "fabric.mynet.peers" {
				p := rawVal.(*[]*grpcconn.ConnectionConfig)
				*p = []*grpcconn.ConnectionConfig{
					{Address: "p1", Usage: ""},
					{Address: "p2", Usage: "UNKNOWN"}, // should log warning and be ignored for typed mapping
				}
				return nil
			}
			return nil
		}
		svc, err := config.NewService(m, "mynet", false)
		require.NoError(t, err)

		// should fallback to anything
		picked := svc.PickPeer(driver.PeerForQuery)
		require.NotNil(t, picked)
		require.Equal(t, "p1", picked.Address)
	})

	t.Run("TranslatePath", func(t *testing.T) {
		t.Parallel()
		m := &mock.Configuration{}
		svc := &config.Service{Configuration: m}
		m.TranslatePathReturns("translated-path")
		require.Equal(t, "translated-path", svc.TranslatePath("original-path"))
	})

	t.Run("Channels", func(t *testing.T) {
		t.Parallel()
		m := &mock.Configuration{}
		m.IsSetStub = setsAllButRejectedKeys
		m.UnmarshalKeyStub = func(key string, rawVal any) error {
			if key == "fabric.mynet.channels" {
				p := rawVal.(*[]*config.Channel)
				*p = []*config.Channel{
					{Name: "ch1", Default: true},
					{Name: "ch2", Quiet: true},
				}
				return nil
			}
			return nil
		}
		svc, err := config.NewService(m, "mynet", false)
		require.NoError(t, err)

		require.Equal(t, "ch1", svc.DefaultChannel())
		require.ElementsMatch(t, []string{"ch1", "ch2"}, svc.ChannelIDs())
		require.NotNil(t, svc.Channel("ch1"))
		require.NotNil(t, svc.Channel("ch2"))
		require.Equal(t, driver.ChannelConfig(nil), svc.Channel("unknown"))
		require.True(t, svc.IsChannelQuiet("ch2"))
		require.False(t, svc.IsChannelQuiet("ch1"))
		require.False(t, svc.IsChannelQuiet("unknown"))
	})
}

// NewService must reject a size or count that would panic or stall the node once a component
// is built from it, and name the offending key. A value that is valid but not the default must
// pass through unchanged.
func TestNewService_sizeSettings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		network string
		check   func(t *testing.T, svc *config.Service)
		wantErr []string
	}{
		{name: "defaults", check: func(t *testing.T, svc *config.Service) {
			t.Helper()
			assert.Equal(t, 3, svc.MSPCacheSize())
			assert.Equal(t, 10, svc.OrdererConnectionPoolSize())
		}},
		{name: "msp cache disabled", network: "mspCacheSize: 0", check: func(t *testing.T, svc *config.Service) {
			t.Helper()
			assert.Equal(t, 0, svc.MSPCacheSize())
		}},
		{name: "negative msp cache", network: "mspCacheSize: -1", wantErr: []string{"fabric.mynet.mspCacheSize"}},
		{name: "non-integer msp cache", network: "mspCacheSize: lots", wantErr: []string{"fabric.mynet.mspCacheSize"}},
		// A key written without a value is set, so it must not fall back to the default like an
		// absent one does.
		{name: "empty msp cache", network: "mspCacheSize:", wantErr: []string{"fabric.mynet.mspCacheSize"}},
		{name: "empty string msp cache", network: `mspCacheSize: ""`, wantErr: []string{"fabric.mynet.mspCacheSize"}},
		{name: "pool of one", network: "ordering:\n      connectionPoolSize: 1", check: func(t *testing.T, svc *config.Service) {
			t.Helper()
			assert.Equal(t, 1, svc.OrdererConnectionPoolSize())
		}},
		{name: "empty pool", network: "ordering:\n      connectionPoolSize: 0", wantErr: []string{"fabric.mynet.ordering.connectionPoolSize"}},
		{name: "negative pool", network: "ordering:\n      connectionPoolSize: -1", wantErr: []string{"fabric.mynet.ordering.connectionPoolSize"}},
		{name: "default workers", network: "channels:\n      - name: ch1\n        finality:\n          eventQueueWorkers: 0", check: func(t *testing.T, svc *config.Service) {
			t.Helper()
			assert.Equal(t, 1, svc.Channel("ch1").FinalityEventQueueWorkers())
		}},
		{name: "negative workers", network: "channels:\n      - name: ch1\n        finality:\n          eventQueueWorkers: -1", wantErr: []string{"fabric.mynet.channels", "finality.eventQueueWorkers", "ch1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			raw := "fabric:\n  mynet:\n    default: true\n    " + tt.network
			p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(raw))
			require.NoError(t, err)

			svc, err := config.NewService(p, "mynet", true)
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				tt.check(t, svc)
				return
			}
			for _, want := range tt.wantErr {
				require.ErrorContains(t, err, want)
			}
		})
	}
}

// setsAllButRejectedKeys answers true for any key except the ones the TLS migration
// removed and the size settings NewService validates. A blanket IsSet -> true would claim
// fabric.<net>.ordering.tlsEnabled is configured, and NewService rejects a network still
// carrying it — correctly, so the mock has to be specific rather than the check made lenient.
// The size keys are left out too: NewService rejects them when the mock answers with an empty value.
func setsAllButRejectedKeys(key string) bool {
	switch strings.ToLower(key) {
	case "fabric.mynet.ordering.tlsenabled", "fabric.mynet.ordering.tlsclientauthrequired",
		"fabric.ordering.tlsenabled", "fabric.ordering.tlsclientauthrequired",
		"fabric.network.ordering.tlsenabled", "fabric.network.ordering.tlsclientauthrequired",
		"fabric.mynet.mspcachesize", "fabric.mynet.ordering.connectionpoolsize":
		return false
	}
	return true
}

// The keepalive accessors read fabric.<network>.keepalive, loaded through the real
// configuration provider so that key lookup, prefixing and decoding are all covered.
func TestKeepAliveAccessors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		keepalive   string
		wantConfig  *grpcconn.ClientKeepAliveConfig
		wantTimeout time.Duration
	}{
		{
			name:        "absent",
			wantTimeout: 10 * time.Second,
		},
		{
			name: "documented keys",
			keepalive: `
      time: 2m
      timeout: 20s
      permit-without-stream: true`,
			wantConfig:  &grpcconn.ClientKeepAliveConfig{Time: 2 * time.Minute, Timeout: 20 * time.Second, PermitWithoutStream: true},
			wantTimeout: 10 * time.Second,
		},
		{
			name: "zero time, no keepalive",
			keepalive: `
      time: 0s
      timeout: 20s`,
			wantTimeout: 10 * time.Second,
		},
		{
			name: "no time, no keepalive",
			keepalive: `
      timeout: 20s
      permit-without-stream: true`,
			wantTimeout: 10 * time.Second,
		},
		{
			name: "connection timeout only",
			keepalive: `
      connectionTimeout: 7s`,
			wantTimeout: 7 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			raw := `
fabric:
  enabled: true
  mynet:
    default: true`
			if tt.keepalive != "" {
				raw += "\n    keepalive:" + tt.keepalive
			}
			p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(raw))
			require.NoError(t, err)
			svc, err := config.NewService(p, "mynet", true)
			require.NoError(t, err)

			assert.Equal(t, tt.wantConfig, svc.ClientKeepAliveConfig())
			assert.Equal(t, tt.wantTimeout, svc.ClientConnTimeout())
		})
	}
}

// TestNewService_vaultPersistence pins how NewService reads fabric.<network>.vault.persistence.
// The key names a persistence under fsc.persistences. A map under it, such as an opts block
// carrying a Postgres dataSource, must fail without the error printing the value.
func TestNewService_vaultPersistence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		vault   string
		want    dbdriver.PersistenceName
		wantErr bool
	}{
		{name: "unset"},
		{name: "name", vault: "persistence: mydb", want: "mydb"},
		{name: "map", vault: "persistence:\n        opts:\n          dataSource: host=db password=SECRET", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("fabric:\n  mynet:\n    default: true\n    vault:\n      " + tt.vault))
			require.NoError(t, err)

			svc, err := config.NewService(p, "mynet", true)
			if tt.wantErr {
				require.ErrorContains(t, err, "fabric.mynet.vault.persistence")
				assert.NotContains(t, err.Error(), "SECRET")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, svc.VaultPersistenceName())
		})
	}
}

// TestNewService_vaultPersistenceFromEnv covers a CORE_FABRIC_<NETWORK>_VAULT_PERSISTENCE_OPTS_DATASOURCE
// override. It turns a valid persistence name into a map, and the error must not print the dataSource.
func TestNewService_vaultPersistenceFromEnv(t *testing.T) { //nolint:paralleltest // t.Setenv
	t.Setenv("CORE_FABRIC_MYNET_VAULT_PERSISTENCE_OPTS_DATASOURCE", "host=db password=SECRET")
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("fabric:\n  mynet:\n    default: true\n    vault:\n      persistence: mydb"))
	require.NoError(t, err)

	_, err = config.NewService(p, "mynet", true)
	require.ErrorContains(t, err, "fabric.mynet.vault.persistence")
	assert.NotContains(t, err.Error(), "SECRET")
}

// DriverName returns the platform a configured alias names, and any other driver as configured.
func TestNewService_driverAlias(t *testing.T) {
	t.Parallel()
	for configured, want := range map[string]string{testDriverAlias: "generic", "generic": "generic", "": "generic", "other": "other"} {
		m := &mock.Configuration{}
		m.IsSetReturnsOnCall(0, true)
		m.GetStringReturnsOnCall(0, configured)
		svc, err := config.NewService(m, "mynet", false)
		require.NoError(t, err, configured)
		require.Equal(t, want, svc.DriverName(), configured)
	}
}

// testDriverAlias is another name of the driver generic.
const testDriverAlias = "generic-old"

func init() { protos.RegisterPlatformAlias(testDriverAlias, "generic") }
