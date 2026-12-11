/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rejection"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/security"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

func TestNilDependencies(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		build func() (*Transaction, error)
		err   string
	}{
		"newWithOptions": {func() (*Transaction, error) {
			return newWithOptions(context.Background(), nil, nil, false)
		}, "service provider must be set"},
		"NewTransactionWith": {func() (*Transaction, error) {
			return NewTransactionWith(context.Background(), nil)
		}, "service provider must be set"},
		"NewTransactionFromEnvelopeBytes": {func() (*Transaction, error) {
			return NewTransactionFromEnvelopeBytes(context.Background(), nil, []byte("raw"))
		}, "service provider must be set"},
		"NewTransaction": {func() (*Transaction, error) {
			return NewTransaction(nil)
		}, "view context must be set"},
		"NewTransactionFromBytes": {func() (*Transaction, error) {
			return NewTransactionFromBytes(nil, []byte("raw"))
		}, "view context must be set"},
		"NewTransactionFromPeer": {func() (*Transaction, error) {
			return NewTransactionFromPeer(nil, []byte("peer"), []byte("raw"))
		}, "view context must be set"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tx, err := c.build()
			require.EqualError(t, err, c.err)
			require.Nil(t, tx)
		})
	}
}

// countingMetrics counts every Add on its counters by label values.
type countingMetrics struct {
	metrics.Provider
	mu     sync.Mutex
	counts map[string]float64
}

func (m *countingMetrics) NewCounter(metrics.CounterOpts) metrics.Counter {
	m.counts = map[string]float64{}
	return &countingCounter{p: m}
}

type countingCounter struct {
	p      *countingMetrics
	labels string
}

func (c *countingCounter) With(labelValues ...string) metrics.Counter {
	return &countingCounter{p: c.p, labels: c.labels + strings.Join(labelValues, "|")}
}

func (c *countingCounter) Add(delta float64) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	c.p.counts[c.labels] += delta
}

func (m *countingMetrics) count(kind security.Kind) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counts["kind|"+string(kind)]
}

// receiveFixture is a view context on two networks, net1 (the default) and net2,
// that both have a channel ch1, with different genesis hashes. Each network
// decodes every received transaction into its own transaction, dtx on net1 and
// dtx2 on net2. The session of the context is from caller.
type receiveFixture struct {
	ctx     *viewmock.Context
	dtx     *fdrivermock.Transaction
	tm      *fdrivermock.TransactionManager
	cm      *fdrivermock.ChannelMembership
	conf    *fdrivermock.ConfigService
	dtx2    *fdrivermock.Transaction
	cm2     *fdrivermock.ChannelMembership
	ch2     *fdrivermock.Channel
	nets    [2]*receiveNetwork
	fnsp    *fdrivermock.FabricNetworkServiceProvider
	metrics *countingMetrics
}

var (
	net1Key = &driver.ChannelKey{Platform: "fabric", Channel: "ch1", GenesisHash: []byte("genesis1")}
	net2Key = &driver.ChannelKey{Platform: "fabric", Channel: "ch1", GenesisHash: []byte("genesis2")}
)

// keyedRaw returns the bytes of a serialized transaction that carries key.
func keyedRaw(t *testing.T, key *driver.ChannelKey) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"Key": key})
	require.NoError(t, err)
	return raw
}

// legacyRaw is the bytes of a serialized transaction without a key.
var legacyRaw = []byte("{}")

func newReceiveFixture(t *testing.T, caller view.Identity) *receiveFixture {
	t.Helper()
	f := &receiveFixture{ctx: &viewmock.Context{}, metrics: &countingMetrics{}}
	fns1, _ := newReceiveNetwork("net1", net1Key)
	fns2, ch2 := newReceiveNetwork("net2", net2Key)
	f.dtx, f.tm, f.cm, f.conf = fns1.dtx, fns1.tm, fns1.cm, fns1.conf
	f.dtx2, f.cm2, f.ch2 = fns2.dtx, fns2.cm, ch2
	f.nets = [2]*receiveNetwork{fns1, fns2}

	fnsp := &fdrivermock.FabricNetworkServiceProvider{}
	f.fnsp = fnsp
	fnsp.NamesReturns([]string{"net1", "net2"})
	fnsp.DefaultNameReturns("net1")
	fnsp.FabricNetworkServiceCalls(func(id string) (driver.FabricNetworkService, error) {
		switch id {
		case "", "net1":
			return fns1.FabricNetworkService, nil
		case "net2":
			return fns2.FabricNetworkService, nil
		}
		return nil, errors.Errorf("network [%s] not found", id)
	})
	nsp := fabric.NewNetworkServiceProvider(fnsp, nil)
	rejections := security.NewRejections(f.metrics)

	f.ctx.ContextReturns(t.Context())
	f.ctx.GetServiceCalls(func(v any) (any, error) {
		switch v {
		case reflect.TypeFor[*fabric.NetworkServiceProvider]():
			return nsp, nil
		case reflect.TypeFor[*security.Rejections]():
			return rejections, nil
		}
		return nil, errors.New("service not found")
	})
	session := &viewmock.Session{}
	session.InfoReturns(view.SessionInfo{Caller: caller})
	f.ctx.SessionReturns(session)
	return f
}

// receiveNetwork is a network of receiveFixture with the mocks a test inspects.
type receiveNetwork struct {
	*fdrivermock.FabricNetworkService
	dtx  *fdrivermock.Transaction
	tm   *fdrivermock.TransactionManager
	cm   *fdrivermock.ChannelMembership
	conf *fdrivermock.ConfigService
}

// newReceiveNetwork returns a network named name with one channel ch1 whose key
// is key, and that channel.
func newReceiveNetwork(name string, key *driver.ChannelKey) (*receiveNetwork, *fdrivermock.Channel) {
	n := &receiveNetwork{
		FabricNetworkService: &fdrivermock.FabricNetworkService{},
		dtx:                  &fdrivermock.Transaction{},
		tm:                   &fdrivermock.TransactionManager{},
		cm:                   &fdrivermock.ChannelMembership{},
		conf:                 &fdrivermock.ConfigService{},
	}
	n.dtx.NetworkReturns(name)
	n.dtx.ChannelReturns("ch1")
	n.dtx.IDReturns(testTxID)
	n.dtx.NonceReturns(testNonce)
	n.dtx.CreatorReturns(testCreator)
	n.tm.NewTransactionFromBytesReturns(n.dtx, nil)
	n.tm.NewTransactionFromEnvelopeBytesReturns(n.dtx, nil)
	n.tm.ComputeTxIDStub = func(id *driver.TxIDComponents) (string, error) {
		return protoutil.ComputeTxID(id.Nonce, id.Creator), nil
	}
	n.conf.DriverNameReturns("fabric")
	n.conf.ChannelIDsReturns([]string{"ch1"})

	ch := &fdrivermock.Channel{}
	ch.NameReturns("ch1")
	ch.ChannelMembershipReturns(n.cm)
	ch.ChannelKeyReturns(key, nil)
	n.NameReturns(name)
	n.ChannelReturns(ch, nil)
	n.TransactionManagerReturns(n.tm)
	n.ConfigServiceReturns(n.conf)
	n.LocalMembershipReturns(&fdrivermock.LocalMembership{})
	return n, ch
}

func TestNewTransaction_WithTxID(t *testing.T) {
	t.Parallel()
	nonce := []byte("nonce-1")
	creator := view.Identity("creator-1")

	fakeSP := &viewmock.ServiceProvider{}
	fakeFNSP := &fdrivermock.FabricNetworkServiceProvider{}
	fakeFNS := &fdrivermock.FabricNetworkService{}
	fakeFNS.NameReturns("net1")
	fakeFNSP.FabricNetworkServiceReturns(fakeFNS, nil)
	fakeNSP := fabric.NewNetworkServiceProvider(fakeFNSP, nil)
	fakeSP.GetServiceCalls(func(v any) (any, error) {
		if v == reflect.TypeFor[*fabric.NetworkServiceProvider]() {
			return fakeNSP, nil
		}
		return nil, errors.New("service not found")
	})
	fakeCH := &fdrivermock.Channel{}
	fakeCH.NameReturns("ch1")
	fakeFNS.ChannelReturns(fakeCH, nil)

	mgr := transaction.NewManager()
	mgr.AddTransactionFactory(driver.EndorserTransaction, transaction.NewEndorserTransactionFactory("net1", fakeFNS, nil))
	fakeFNS.TransactionManagerReturns(mgr)

	t.Run("set", func(t *testing.T) {
		t.Parallel()
		tx, err := newWithOptions(t.Context(), fakeSP, nil, false,
			fabric.WithChannel("ch1"),
			fabric.WithCreator(creator),
			fabric.WithNonce(nonce),
			fabric.WithTxID("tx1"),
		)
		require.NoError(t, err)
		require.Equal(t, "tx1", tx.ID())
	})

	t.Run("derived", func(t *testing.T) {
		t.Parallel()
		tx, err := newWithOptions(t.Context(), fakeSP, nil, false,
			fabric.WithChannel("ch1"),
			fabric.WithCreator(creator),
			fabric.WithNonce(nonce),
		)
		require.NoError(t, err)
		require.Equal(t, protoutil.ComputeTxID(nonce, creator), tx.ID())
	})
}

// TestNewTransactionWith_PicksNetwork checks that fabric.WithNetwork picks the network a new
// transaction is created on, and that the default network is used without it.
func TestNewTransactionWith_PicksNetwork(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts []fabric.TransactionOption
		want int
	}{
		{name: "default", want: 0},
		{name: "net2", opts: []fabric.TransactionOption{fabric.WithNetwork("net2")}, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newReceiveFixture(t, nil)
			for _, n := range f.nets {
				n.tm.NewTransactionReturns(n.dtx, nil)
			}
			opts := append([]fabric.TransactionOption{fabric.WithCreator(testCreator)}, tc.opts...)
			tx, err := NewTransactionWith(t.Context(), f.ctx, opts...)
			require.NoError(t, err)
			require.Equal(t, f.nets[tc.want].Name(), tx.Network())
			require.Equal(t, 1, f.nets[tc.want].tm.NewTransactionCallCount())
			require.Equal(t, 0, f.nets[1-tc.want].tm.NewTransactionCallCount())
		})
	}
}

func TestNewTransactionFromBytes_RejectsForgedTxID(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.dtx.IDReturns("forged")

	_, err := NewTransactionFromBytes(f.ctx, legacyRaw)
	require.ErrorIs(t, err, ErrRejectedTransaction)
	require.InDelta(t, 1, f.metrics.count(rejection.KindInvalidTx), 0)
	// The error, which is also the reason the rejection reports, names the cause.
	require.Contains(t, err.Error(), `tx "forged": txID is not derived from nonce and creator`)
}

func TestNewTransactionFromBytes_Valid(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))

	tx, err := NewTransactionFromBytes(f.ctx, legacyRaw)
	require.NoError(t, err)
	require.Equal(t, testTxID, tx.ID())
	require.Equal(t, testCreator, []byte(f.cm.IsValidArgsForCall(0)))
}

// A channel without configuration is a retryable condition, not a rejection.
func TestNewTransactionFromBytes_MSPNotInitializedNotCounted(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.cm.IsValidReturns(driver.ErrNotInitialized)

	_, err := NewTransactionFromBytes(f.ctx, legacyRaw)
	require.ErrorIs(t, err, driver.ErrNotInitialized)
	require.Zero(t, f.metrics.count(rejection.KindInvalidTx))
}

// A transaction read from a session the view opened itself is reported under
// the peer passed in, so NewTransactionFromPeer never consults the session of
// the view context.
func TestNewTransactionFromPeer_DoesNotUseContextSession(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("carol"))
	f.dtx.IDReturns("forged")

	_, err := NewTransactionFromPeer(f.ctx, []byte("dave"), legacyRaw)
	require.ErrorIs(t, err, ErrRejectedTransaction)
	require.InDelta(t, 1, f.metrics.count(rejection.KindInvalidTx), 0)
	require.Zero(t, f.ctx.SessionCallCount())
}

// A transaction is decoded and validated on the network its key names, whichever
// network is the default.
func TestNewTransactionFromBytes_RoutesByChannelKey(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		key        *driver.ChannelKey
		network    string
		validateOn func(*receiveFixture) *fdrivermock.ChannelMembership
		otherOn    func(*receiveFixture) *fdrivermock.ChannelMembership
	}{
		"default network": {net1Key, "net1", func(f *receiveFixture) *fdrivermock.ChannelMembership { return f.cm }, func(f *receiveFixture) *fdrivermock.ChannelMembership { return f.cm2 }},
		"other network":   {net2Key, "net2", func(f *receiveFixture) *fdrivermock.ChannelMembership { return f.cm2 }, func(f *receiveFixture) *fdrivermock.ChannelMembership { return f.cm }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReceiveFixture(t, []byte("bob"))

			tx, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, c.key))
			require.NoError(t, err)
			require.Equal(t, c.network, tx.Network())
			require.Equal(t, c.network, tx.FabricNetworkService().Name())
			require.Equal(t, 1, c.validateOn(f).IsValidCallCount(), "validated on the routed network")
			require.Zero(t, c.otherOn(f).IsValidCallCount(), "not validated on the other network")
		})
	}
}

// A transaction valid on the non-default network passes there even though the
// default network would reject its creator.
func TestNewTransactionFromBytes_ValidatesOnRoutedNetwork(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.cm.IsValidReturns(errors.New("unknown MSP"))

	tx, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net2Key))
	require.NoError(t, err)
	require.Equal(t, "net2", tx.Network())
	require.Zero(t, f.metrics.count(rejection.KindInvalidTx))
}

func TestNewTransactionFromBytes_RejectsUnknownChannelKey(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]*driver.ChannelKey{
		"genesis hash": {Platform: "fabric", Channel: "ch1", GenesisHash: []byte("other")},
		"channel":      {Platform: "fabric", Channel: "ch2", GenesisHash: []byte("genesis1")},
		"platform":     {Platform: "fabricx", Channel: "ch1", GenesisHash: []byte("genesis1")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReceiveFixture(t, []byte("bob"))

			_, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, key))
			require.ErrorContains(t, err, "no local network matches channel ["+key.Channel+"]")
			require.Zero(t, f.tm.NewTransactionFromBytesCallCount(), "nothing is decoded")
		})
	}
}

// A channel whose genesis hash cannot be read does not match; the transaction is
// rejected rather than built on another network.
func TestNewTransactionFromBytes_RejectsWhileGenesisHashUnknown(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.ch2.ChannelKeyReturns(nil, errors.New("ledger unavailable"))

	_, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net2Key))
	require.ErrorContains(t, err, "no local network matches channel [ch1]")
	require.ErrorContains(t, err, "network [net2]: genesis hash unknown: ledger unavailable")
	require.Zero(t, f.tm.NewTransactionFromBytesCallCount(), "not built on the default network")
}

// Bytes without a key come from a node that does not send one and are decoded on
// the default network.
func TestNewTransactionFromBytes_LegacyBytesUseDefaultNetwork(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))

	tx, err := NewTransactionFromBytes(f.ctx, legacyRaw)
	require.NoError(t, err)
	require.Equal(t, "net1", tx.Network())
}

// The key names the network; a transaction on another channel of it is rejected.
func TestNewTransactionFromBytes_RejectsChannelMismatch(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.dtx2.ChannelReturns("ch2")

	_, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net2Key))
	require.ErrorContains(t, err, "transaction channel [ch2] does not match its channel key [ch1]")
}

// A network that fails to load does not prevent routing to another one.
func TestNewTransactionFromBytes_SkipsFailingNetwork(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.fnsp.NamesReturns([]string{"broken", "net1", "net2"})

	tx, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net2Key))
	require.NoError(t, err)
	require.Equal(t, "net2", tx.Network())
}

// Two local networks with the same channel key, as when one network is configured
// under two names: the default network wins if it is one of them.
func TestNewTransactionFromBytes_SameKeyPrefersDefault(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.ch2.ChannelKeyReturns(net1Key, nil)

	tx, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net1Key))
	require.NoError(t, err)
	require.Equal(t, "net1", tx.Network())
}

// Without the default network among them, several matches are an error.
func TestNewTransactionFromBytes_SameKeyWithoutDefaultIsAmbiguous(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))
	f.ch2.ChannelKeyReturns(net1Key, nil)
	f.fnsp.DefaultNameReturns("other")

	_, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, net1Key))
	require.ErrorContains(t, err, "networks [net1 net2] all match channel [ch1] and none is the default network")
}

// An envelope is decoded on the network the caller names with fabric.WithNetwork.
func TestNewTransactionFromEnvelopeBytes(t *testing.T) {
	t.Parallel()
	f := newReceiveFixture(t, []byte("bob"))

	for network, want := range map[string]string{"": "net1", "net2": "net2"} {
		tx, err := NewTransactionFromEnvelopeBytes(t.Context(), f.ctx, []byte("envelope"), fabric.WithNetwork(network))
		require.NoError(t, err)
		require.Equal(t, want, tx.FabricNetworkService().Name())
	}
}

// Routing consults only a channel that a network of the key's platform has
// configured: a key naming another channel, or another platform, never makes the
// node open a channel, which would allocate its resources (the Fabric-x driver
// opens a channel of any name). The key matches what an unconfigured ch9 of net2
// would report, so only the configuration check keeps it from matching.
func TestNewTransactionFromBytes_ConsultsOnlyConfiguredChannels(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]*driver.ChannelKey{
		"unconfigured channel": {Platform: "fabric", Channel: "ch9", GenesisHash: []byte("genesis2")},
		"other platform":       {Platform: "fabricx", Channel: "ch1", GenesisHash: []byte("genesis2")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReceiveFixture(t, []byte("bob"))
			f.ch2.ChannelKeyReturns(key, nil)

			_, err := NewTransactionFromBytes(f.ctx, keyedRaw(t, key))
			require.ErrorContains(t, err, "no local network matches channel ["+key.Channel+"]")
			for _, n := range f.nets {
				require.Zero(t, n.ChannelCallCount(), "network [%s] opened a channel", n.Name())
			}
		})
	}
}

// TestNewTransactionFromBytes_UsesTheViewContext checks that the transaction
// manager decodes a received transaction under the view's context.
func TestNewTransactionFromBytes_UsesTheViewContext(t *testing.T) {
	t.Parallel()
	type key struct{}
	f := newReceiveFixture(t, []byte("bob"))
	f.ctx.ContextReturns(context.WithValue(t.Context(), key{}, "view"))

	_, err := NewTransactionFromBytes(f.ctx, legacyRaw)
	require.NoError(t, err)
	require.Equal(t, 1, f.tm.NewTransactionFromBytesCallCount())
	ctx, _, _ := f.tm.NewTransactionFromBytesArgsForCall(0)
	require.Equal(t, "view", ctx.Value(key{}))
}
