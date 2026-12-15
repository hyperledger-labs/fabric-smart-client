/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fns

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperledger/fabric-lib-go/common/flogging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// The fakes below embed their driver interface rather than implementing it in full: the
// provider only reaches a handful of methods, and an unimplemented one nil-panics rather
// than silently returning a zero value.

// stubDriver returns whatever it is configured with, so the newFNS paths can be driven
// individually.
type stubDriver struct {
	nw  driver.FabricNetworkService
	err error

	newCalls []string
}

func (d *stubDriver) New(network string, _ bool) (driver.FabricNetworkService, error) {
	d.newCalls = append(d.newCalls, network)

	return d.nw, d.err
}

type stubFNS struct {
	driver.FabricNetworkService

	configService config.Network
	channels      map[string]driver.Channel
	channelErr    error
	openErr       error
	// events records the calls Open makes, in order: "setup <network>", "open <channel>".
	events *[]string
}

func (f *stubFNS) Open(_ context.Context, channel string) error {
	if f.events != nil {
		*f.events = append(*f.events, "open "+channel)
	}
	return f.openErr
}

func (f *stubFNS) ConfigService() driver.ConfigService { return f.configService }

func (f *stubFNS) Channel(name string) (driver.Channel, error) {
	if f.channelErr != nil {
		return nil, f.channelErr
	}

	return f.channels[name], nil
}

func (f *stubFNS) Close() error {
	var errs []error
	for _, ch := range f.channels {
		errs = append(errs, ch.Close())
	}

	return errors.Join(errs...)
}

type stubConfigService struct {
	config.Network

	channelIDs []string
}

func (c *stubConfigService) ChannelIDs() []string { return c.channelIDs }

type stubChannel struct {
	driver.Channel

	committer *stubCommitter
	delivery  *stubDelivery
	closeErr  error
	onClose   func()

	closed bool
}

func (c *stubChannel) Committer() driver.Committer { return c.committer }
func (c *stubChannel) Delivery() driver.Delivery   { return c.delivery }

func (c *stubChannel) Close() error {
	c.closed = true
	if c.onClose != nil {
		c.onClose()
	}

	return c.closeErr
}

type stubCommitter struct {
	driver.Committer

	started bool
	ctx     context.Context //nolint:containedctx // records the context Start was given
	err     error
}

func (c *stubCommitter) Start(ctx context.Context) error {
	c.started = true
	c.ctx = ctx

	return c.err
}

type stubDelivery struct {
	driver.Delivery

	started bool
	err     error
}

func (d *stubDelivery) Start(context.Context) error {
	d.started = true

	return d.err
}

// newStubFNS assembles a network service with one channel, wired so Start and Stop can
// reach its committer, delivery and Close.
func newStubFNS(channelName string) (*stubFNS, *stubChannel) {
	ch := &stubChannel{committer: &stubCommitter{}, delivery: &stubDelivery{}}

	return &stubFNS{
		configService: &stubConfigService{channelIDs: []string{channelName}},
		channels:      map[string]driver.Channel{channelName: ch},
	}, ch
}

// openAndStart runs Open and then Start on p, as the Fabric module's Init and PostStart do.
func openAndStart(ctx context.Context, p *FSNProvider) error {
	if err := p.Open(ctx); err != nil {
		return err
	}
	return p.Start(ctx)
}

// newProviderWithDriver builds a provider over baseYAML, whose single network names the
// "fabric" driver.
func newProviderWithDriver(t *testing.T, d Driver) *FSNProvider {
	t.Helper()

	provider, err := NewFSNProvider(
		newTestService(t, baseYAML),
		[]NamedDriver{{Name: "fabric", Driver: d}},
		nil,
	)
	require.NoError(t, err)

	return provider
}

// TestFSNProvider_DefaultName checks the default network's name is reported.
func TestFSNProvider_DefaultName(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "default", newProviderWithDriver(t, &stubDriver{}).DefaultName())
}

// TestFabricNetworkService_InstantiatesAndCaches checks the network is built on first
// access and served from the cache afterwards.
func TestFabricNetworkService_InstantiatesAndCaches(t *testing.T) {
	t.Parallel()

	nw, _ := newStubFNS("default-channel")
	d := &stubDriver{nw: nw}
	provider := newProviderWithDriver(t, d)

	first, err := provider.FabricNetworkService("default")
	require.NoError(t, err)
	assert.Same(t, nw, first)

	second, err := provider.FabricNetworkService("default")
	require.NoError(t, err)
	assert.Same(t, first, second)
	assert.Len(t, d.newCalls, 1, "the driver is only asked once")
}

// blockingDriver blocks New of the network named block until release delivers or closes. It
// returns nw, or a new stub when nw is nil.
type blockingDriver struct {
	block   string
	nw      driver.FabricNetworkService
	entered chan struct{}
	release chan struct{}
}

func (d *blockingDriver) New(network string, _ bool) (driver.FabricNetworkService, error) {
	if network == d.block {
		close(d.entered)
		<-d.release
	}
	if d.nw != nil {
		return d.nw, nil
	}
	nw, _ := newStubFNS("ch")

	return nw, nil
}

// TestFabricNetworkService_BuildsDoNotBlockOtherNetworks checks a network still being
// built does not hold up the build of another one.
func TestFabricNetworkService_BuildsDoNotBlockOtherNetworks(t *testing.T) {
	t.Parallel()

	const twoNetworksYAML = `
fabric:
  enabled: true
  slow:
    default: true
    driver: blocking
    channels:
      - Name: ch
  fast:
    driver: blocking
    channels:
      - Name: ch
`
	d := &blockingDriver{block: "slow", entered: make(chan struct{}), release: make(chan struct{})}
	provider, err := NewFSNProvider(newTestService(t, twoNetworksYAML), []NamedDriver{{Name: "blocking", Driver: d}}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { close(d.release) }) // frees the slow build if the test fails first

	slowDone := make(chan error, 1)
	go func() {
		_, err := provider.FabricNetworkService("slow")
		slowDone <- err
	}()
	<-d.entered

	fastDone := make(chan error, 1)
	go func() {
		_, err := provider.FabricNetworkService("fast")
		fastDone <- err
	}()
	select {
	case err := <-fastDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("building network [fast] waited for network [slow]")
	}

	d.release <- struct{}{}
	require.NoError(t, <-slowDone)
}

// TestFabricNetworkService_EmptyNameUsesDefault checks an empty name resolves to the
// default network.
func TestFabricNetworkService_EmptyNameUsesDefault(t *testing.T) {
	t.Parallel()

	nw, _ := newStubFNS("default-channel")
	d := &stubDriver{nw: nw}

	got, err := newProviderWithDriver(t, d).FabricNetworkService("")

	require.NoError(t, err)
	assert.Same(t, nw, got)
	assert.Equal(t, []string{"default"}, d.newCalls)
}

// TestFabricNetworkService_UnknownNetwork checks a name that is not configured is reported.
func TestFabricNetworkService_UnknownNetwork(t *testing.T) {
	t.Parallel()

	_, err := newProviderWithDriver(t, &stubDriver{}).FabricNetworkService("not-configured")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not-configured")
}

// TestNewFNS_DriverNotRegistered checks a network naming a driver the provider was not
// given is reported rather than falling back to another driver.
func TestNewFNS_DriverNotRegistered(t *testing.T) {
	t.Parallel()

	provider, err := NewFSNProvider(newTestService(t, baseYAML), nil, nil)
	require.NoError(t, err)

	_, err = provider.FabricNetworkService("default")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "fabric")
}

// TestNewFNS_DriverFails checks a driver error is propagated.
func TestNewFNS_DriverFails(t *testing.T) {
	t.Parallel()

	d := &stubDriver{err: errors.New("driver exploded")}

	_, err := newProviderWithDriver(t, d).FabricNetworkService("default")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "driver exploded")
}

// TestStart checks every channel of every configured network has its committer and
// delivery service started.
func TestStart(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")

	require.NoError(t, openAndStart(t.Context(), newProviderWithDriver(t, &stubDriver{nw: nw})))

	assert.True(t, ch.committer.started)
	assert.True(t, ch.delivery.started)
}

// TestStart_CommitterFails checks a committer that will not start is reported.
func TestStart_CommitterFails(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	ch.committer.err = errors.New("committer exploded")

	err := openAndStart(t.Context(), newProviderWithDriver(t, &stubDriver{nw: nw}))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "committer exploded")
	assert.False(t, ch.delivery.started, "delivery is not started after the committer fails")
}

// TestStart_DeliveryFails checks a delivery service that will not start is reported.
func TestStart_DeliveryFails(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	ch.delivery.err = errors.New("delivery exploded")

	err := openAndStart(t.Context(), newProviderWithDriver(t, &stubDriver{nw: nw}))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "delivery exploded")
}

// TestStart_ChannelFails checks a channel that cannot be resolved is reported.
func TestStart_ChannelFails(t *testing.T) {
	t.Parallel()

	nw, _ := newStubFNS("default-channel")
	nw.channelErr = errors.New("no such channel")

	err := openAndStart(t.Context(), newProviderWithDriver(t, &stubDriver{nw: nw}))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no such channel")
}

// Open runs the network setup, then opens each channel, and starts nothing; Start starts them.
func TestStart_SetupThenOpen(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	var events []string
	nw.events = &events
	p := newProviderWithDriver(t, &stubDriver{nw: nw})
	p.SetNetworkSetup(func(network string) error {
		events = append(events, "setup "+network)
		return nil
	})

	require.NoError(t, p.Open(t.Context()))
	assert.Equal(t, []string{"setup default", "open default-channel"}, events)
	assert.False(t, ch.committer.started, "Open starts nothing")

	require.NoError(t, p.Start(t.Context()))
	assert.True(t, ch.committer.started)
	assert.True(t, ch.delivery.started)
}

// Start before Open fails and starts nothing.
func TestStart_BeforeOpen(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")

	require.ErrorContains(t, newProviderWithDriver(t, &stubDriver{nw: nw}).Start(t.Context()), "call Open before Start")
	assert.False(t, ch.committer.started)
}

// A channel that fails to open fails Open before any committer starts.
func TestStart_OpenFails(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	nw.openErr = errors.New("open exploded")

	err := openAndStart(t.Context(), newProviderWithDriver(t, &stubDriver{nw: nw}))

	require.ErrorContains(t, err, "open exploded")
	assert.False(t, ch.committer.started)
}

// A failing network setup fails Open before any channel opens.
func TestStart_SetupFails(t *testing.T) {
	t.Parallel()

	nw, _ := newStubFNS("default-channel")
	var events []string
	nw.events = &events
	p := newProviderWithDriver(t, &stubDriver{nw: nw})
	p.SetNetworkSetup(func(string) error { return errors.New("setup exploded") })

	require.ErrorContains(t, p.Open(t.Context()), "setup exploded")
	assert.Empty(t, events)
}

// AddNetwork brings a new network to the stage the provider is in: before Open it only adds
// the configuration, and Open and Start take the network with the others; after Open it opens
// the network's channels; after Start it also starts them, under the context Start was given,
// not the one AddNetwork was given.
func TestAddNetwork_CatchesUp(t *testing.T) {
	t.Parallel()

	const added = `
fabric:
  network2:
    driver: fabric
    channels:
      - Name: mychannel
`
	type key struct{}
	newProvider := func(t *testing.T) (*FSNProvider, *stubChannel, *[]string, *stubDriver) {
		t.Helper()
		nw, ch := newStubFNS("mychannel")
		events := &[]string{}
		nw.events = events
		d := &stubDriver{nw: nw}
		p := newProviderWithDriver(t, d)
		p.SetNetworkSetup(func(network string) error {
			*events = append(*events, "setup "+network)
			return nil
		})
		return p, ch, events, d
	}

	t.Run("before Open", func(t *testing.T) {
		t.Parallel()
		p, ch, events, _ := newProvider(t)

		require.NoError(t, p.AddNetwork(t.Context(), []byte(added)))
		assert.Empty(t, *events, "nothing opens before Open")

		require.NoError(t, openAndStart(t.Context(), p))
		assert.ElementsMatch(t, []string{"setup default", "open mychannel", "setup network2", "open mychannel"}, *events, "Open opens both networks, which share the stub")
		assert.True(t, ch.committer.started)
	})

	t.Run("after Open", func(t *testing.T) {
		t.Parallel()
		p, ch, events, _ := newProvider(t)
		require.NoError(t, p.Open(t.Context()))
		*events = nil

		require.NoError(t, p.AddNetwork(t.Context(), []byte(added)))
		assert.Equal(t, []string{"setup network2", "open mychannel"}, *events, "only the new network opens")
		assert.False(t, ch.committer.started, "nothing starts before Start")
	})

	t.Run("after Start", func(t *testing.T) {
		t.Parallel()
		p, ch, events, d := newProvider(t)
		node := context.WithValue(t.Context(), key{}, "node")
		require.NoError(t, openAndStart(node, p))
		*events = nil
		ch.committer.ctx = nil

		view, cancel := context.WithCancel(t.Context())
		require.NoError(t, p.AddNetwork(view, []byte(added)))
		cancel()

		assert.Equal(t, []string{"setup network2", "open mychannel"}, *events, "only the new network opens")
		assert.Equal(t, []string{"default", "network2"}, d.newCalls)
		require.NotNil(t, ch.committer.ctx, "the new network's committer started")
		assert.Equal(t, "node", ch.committer.ctx.Value(key{}), "the committer runs under the node context")
		require.NoError(t, ch.committer.ctx.Err(), "the end of AddNetwork's context does not stop the committer")
	})
}

// TestStart_NetworkFails checks a network that cannot be instantiated is reported.
func TestStart_NetworkFails(t *testing.T) {
	t.Parallel()

	d := &stubDriver{err: errors.New("driver exploded")}

	err := openAndStart(t.Context(), newProviderWithDriver(t, d))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "driver exploded")
}

// TestStop checks every channel is closed.
func TestStop(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	provider := newProviderWithDriver(t, &stubDriver{nw: nw})
	require.NoError(t, openAndStart(t.Context(), provider))

	require.NoError(t, provider.Stop())

	assert.True(t, ch.closed)
}

// TestStop_ChannelCloseFails checks a channel that fails to close is reported by Stop.
func TestStop_ChannelCloseFails(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	ch.closeErr = errors.New("close exploded")
	provider := newProviderWithDriver(t, &stubDriver{nw: nw})
	require.NoError(t, openAndStart(t.Context(), provider))

	require.ErrorContains(t, provider.Stop(), "close exploded")
	assert.True(t, ch.closed)
}

// TestStop_NetworkNotInstantiated checks Stop does not instantiate a network just to close it.
func TestStop_NetworkNotInstantiated(t *testing.T) {
	t.Parallel()

	d := &stubDriver{err: errors.New("driver exploded")}

	require.NoError(t, newProviderWithDriver(t, d).Stop())

	assert.Empty(t, d.newCalls)
}

// TestStop_KeepsStoppedNetworks checks a lookup while Stop runs gets the stopped network
// instead of building a new one.
func TestStop_KeepsStoppedNetworks(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	d := &stubDriver{nw: nw}
	provider := newProviderWithDriver(t, d)
	_, err := provider.FabricNetworkService("default")
	require.NoError(t, err)
	var late driver.FabricNetworkService
	ch.onClose = func() { late, _ = provider.FabricNetworkService("default") }

	require.NoError(t, provider.Stop())

	assert.Same(t, nw, late)
	assert.Equal(t, []string{"default"}, d.newCalls)
}

// TestStop_WaitsForNetworkBeingBuilt checks Stop closes a network that is still being built
// when Stop starts, instead of leaving it open.
func TestStop_WaitsForNetworkBeingBuilt(t *testing.T) {
	t.Parallel()

	nw, ch := newStubFNS("default-channel")
	d := &blockingDriver{block: "default", nw: nw, entered: make(chan struct{}), release: make(chan struct{})}
	provider := newProviderWithDriver(t, d)

	built := make(chan error, 1)
	go func() {
		_, err := provider.FabricNetworkService("default")
		built <- err
	}()
	<-d.entered

	stopped := make(chan error, 1)
	go func() { stopped <- provider.Stop() }()
	select {
	case <-stopped:
		t.Fatal("Stop returned while network [default] was still being built")
	case <-time.After(100 * time.Millisecond):
	}
	close(d.release)
	require.NoError(t, <-built)
	require.NoError(t, <-stopped)
	assert.True(t, ch.closed)
}

// stubServiceProvider returns whatever it is configured with, for the service-lookup paths.
type stubServiceProvider struct {
	service any
	err     error
}

func (p *stubServiceProvider) GetService(any) (any, error) { return p.service, p.err }

// TestGetFabricNetworkServiceProvider covers the three outcomes of the service lookup.
func TestGetFabricNetworkServiceProvider(t *testing.T) {
	t.Parallel()

	t.Run("returns the registered provider", func(t *testing.T) {
		t.Parallel()

		registered := newProviderWithDriver(t, &stubDriver{})

		got, err := GetFabricNetworkServiceProvider(&stubServiceProvider{service: registered})

		require.NoError(t, err)
		assert.Same(t, registered, got)
	})

	t.Run("reports a lookup failure", func(t *testing.T) {
		t.Parallel()

		_, err := GetFabricNetworkServiceProvider(&stubServiceProvider{err: errors.New("not registered")})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not registered")
	})

	t.Run("reports a service of the wrong type", func(t *testing.T) {
		t.Parallel()

		_, err := GetFabricNetworkServiceProvider(&stubServiceProvider{service: "not a provider"})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "unexpected service type")
	})
}

// noDriverYAML configures a default network that names no driver and a second network that
// names the chaguar driver.
const noDriverYAML = `
fabric:
  enabled: true
  default:
    default: true
    channels:
      - Name: default-channel
  other:
    driver: chaguar
    channels:
      - Name: other-channel
`

// TestNewFNS_NoDriverNamedSelectsFabric checks that a network which names no driver is built by
// the fabric driver, even when another registered driver could build it too.
func TestNewFNS_NoDriverNamedSelectsFabric(t *testing.T) {
	t.Parallel()

	fabricNW, _ := newStubFNS("default-channel")
	chaguarNW, _ := newStubFNS("other-channel")
	provider, err := NewFSNProvider(
		newTestService(t, noDriverYAML),
		[]NamedDriver{{Name: "chaguar", Driver: &stubDriver{nw: chaguarNW}}, {Name: "fabric", Driver: &stubDriver{nw: fabricNW}}},
		nil,
	)
	require.NoError(t, err)

	got, err := provider.FabricNetworkService("default")
	require.NoError(t, err)
	assert.Same(t, fabricNW, got)

	got, err = provider.FabricNetworkService("other")
	require.NoError(t, err)
	assert.Same(t, chaguarNW, got)
}

// TestNewFNS_NoDriverNamedFabricNotRegistered checks that a network which names no driver
// fails when the fabric driver is not registered, rather than falling back to another driver.
func TestNewFNS_NoDriverNamedFabricNotRegistered(t *testing.T) {
	t.Parallel()

	nw, _ := newStubFNS("default-channel")
	provider, err := NewFSNProvider(
		newTestService(t, noDriverYAML),
		[]NamedDriver{{Name: "chaguar", Driver: &stubDriver{nw: nw}}},
		nil,
	)
	require.NoError(t, err)

	_, err = provider.FabricNetworkService("default")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "driver [fabric] is not registered")
}

// TestValidateIdentifier covers the three ways an identifier can be rejected.
func TestValidateIdentifier(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		err   string
	}{
		{"empty", "", "cannot be empty"},
		{"too long", strings.Repeat("a", maxIdentifierLength+1), "cannot be longer than"},
		{"illegal characters", "Bad_Name", "illegal characters"},
		{"valid", "my-channel.1", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateIdentifier(tc.input)

			if tc.err == "" {
				assert.NoError(t, err)

				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.err)
		})
	}
}

// TestAddNetwork_RejectsEmptyChannelName checks a channel declared without a name is
// rejected, rather than reaching the identifier rules with an empty string.
func TestAddNetwork_RejectsEmptyChannelName(t *testing.T) {
	t.Parallel()

	provider, err := NewFSNProvider(newTestService(t, baseYAML), nil, nil)
	require.NoError(t, err)

	err = provider.AddNetwork(t.Context(), []byte(`
fabric:
  other:
    driver: fabric
    channels:
      - Name: ""
`))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "channel name is empty")
}

// Building the provider must leave the logging that logging.Init set up in place.
func TestNewFabricNetworkServiceProvider_KeepsLogging(t *testing.T) { //nolint:paralleltest // changes the global logging state
	t.Cleanup(func() { require.NoError(t, logging.Init(logging.Config{Writer: os.Stderr})) })

	var buf bytes.Buffer
	require.NoError(t, logging.Init(logging.Config{LogSpec: "debug", Writer: &buf}))

	_, err := NewFSNProvider(newTestService(t, baseYAML+"logging:\n  spec: info\n"), nil, nil)
	require.NoError(t, err)

	assert.Equal(t, "debug", flogging.Global.Spec(), "spec reset to the config file's")
	logging.MustGetLogger().Info("hello")
	assert.Contains(t, buf.String(), "hello", "writer replaced")
}
