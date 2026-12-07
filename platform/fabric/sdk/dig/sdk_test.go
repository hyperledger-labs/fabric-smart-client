/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	endorsermock "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	sdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdk.DryRunWiring(NewFrom, sdk.WithBool("fabric.enabled", true)))
}

func TestWiring_Disabled(t *testing.T) {
	t.Parallel()
	assert.NoError(t, sdk.DryRunWiring(NewFrom, sdk.WithBool("fabric.enabled", false)))
}

func TestNewSDK(t *testing.T) {
	t.Parallel()
	registry := view.NewServiceProvider()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	require.NoError(t, registry.RegisterService(cfgProvider))

	s := NewSDK(registry)
	require.NotNil(t, s)
	assert.False(t, s.FabricEnabled())
}

func TestSDK_Lifecycle_FabricDisabled(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	baseSDK := newBase(t, dig.New(), cfgProvider)
	s := NewFrom(baseSDK)
	assert.False(t, s.FabricEnabled())

	require.NoError(t, s.Install())
	require.NoError(t, s.Start(t.Context()))
	require.NoError(t, s.PostStart(t.Context()))
}

func TestModule_PostStart_NoFNSProvider(t *testing.T) {
	t.Parallel()
	m := &Module{enabled: true}
	require.ErrorContains(t, m.PostStart(t.Context(), dig.New()), "no fabric network provider found")
}

func TestModule_PostStart_Success(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	fnsProvider, err := core.NewFabricNetworkServiceProvider(cfgProvider, nil, nil)
	require.NoError(t, err)
	m := &Module{enabled: true, fnsProvider: fnsProvider}

	require.NoError(t, m.PostStart(t.Context(), dig.New()))
	require.Same(t, fnsProvider, m.running)

	// Stop stops fnsProvider once.
	require.NoError(t, m.Stop())
	require.Nil(t, m.running)
	require.NoError(t, m.Stop())
}

// postStartCounter is a wrapped SDK that counts its PostStart calls.
type postStartCounter struct {
	fscsdk.SDK
	n int
}

func (c *postStartCounter) PostStart(context.Context) error { c.n++; return nil }

// With Fabric disabled, PostStart runs the wrapped SDK's PostStart once.
func TestSDK_PostStart_FabricDisabled_ForwardsOnce(t *testing.T) {
	t.Parallel()
	cfg, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("fabric:\n  enabled: false\n"))
	require.NoError(t, err)
	parent := &postStartCounter{SDK: newBase(t, dig.New(), cfg)}
	s := NewFrom(parent)
	require.NoError(t, s.Install())
	require.NoError(t, s.PostStart(t.Context()))
	require.Equal(t, 1, parent.n)
}

// With Fabric disabled, Install provides nothing, so the view SDK's store openers do not
// open the Fabric stores.
func TestSDK_Install_FabricDisabled_ProvidesNothing(t *testing.T) {
	t.Parallel()
	cfg, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte("fabric:\n  enabled: false\n"))
	require.NoError(t, err)
	c := dig.New()
	require.NoError(t, NewFrom(newBase(t, c, cfg)).Install())
	require.Error(t, c.Invoke(func(*core.FSNProvider) {}))
	require.Error(t, c.Invoke(func(sdk.StoreOpenerEntry) {}))
}

// stopRecorder is a wrapped SDK that records its Stop.
type stopRecorder struct {
	fscsdk.SDK
	stopped bool
	err     error
}

func (r *stopRecorder) Stop() error {
	r.stopped = true
	return r.err
}

func TestSDK_Stop_StopsWrappedSDK(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	wrapped := &stopRecorder{SDK: newBase(t, dig.New(), cfgProvider), err: errors.New("wrapped failed")}
	s := NewFrom(wrapped)

	require.ErrorIs(t, s.Stop(), wrapped.err)
	require.True(t, wrapped.stopped, "an SDK that never started still stops the SDK it wraps")
}

func TestModule_PostStart_StartError(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  badnet:
    driver: non-existent-driver
`))
	require.NoError(t, err)
	fnsProvider, err := core.NewFabricNetworkServiceProvider(cfgProvider, nil, nil)
	require.NoError(t, err)
	m := &Module{enabled: true, fnsProvider: fnsProvider}

	require.ErrorContains(t, m.PostStart(t.Context(), dig.New()), "failed starting fabric network service provider")
	require.Nil(t, m.running)
}

// configWithNetwork builds a *core.Config that has a network named "testnet" with driver "generic".
func configWithNetwork(t *testing.T) *core.Config {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: generic
`))
	require.NoError(t, err)
	cfg, err := core.NewConfig(p)
	require.NoError(t, err)
	require.Equal(t, []string{"testnet"}, cfg.Names())
	return cfg
}

// configWithMultipleNetworks builds a *core.Config with two networks with different drivers.
func configWithMultipleNetworks(t *testing.T) *core.Config {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  net1:
    default: true
    driver: generic
  net2:
    driver: other
`))
	require.NoError(t, err)
	cfg, err := core.NewConfig(p)
	require.NoError(t, err)
	return cfg
}

// emptyConfig builds a *core.Config with no Fabric networks.
func emptyConfig(t *testing.T) *core.Config {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	cfg, err := core.NewConfig(p)
	require.NoError(t, err)
	return cfg
}

// fakeProcessorManager is a minimal implementation of driver.ProcessorManager that records calls.
type fakeProcessorManager struct {
	defaultProcessor driver.Processor
	err              error
}

func (*fakeProcessorManager) AddProcessor(string, driver.Processor) error { return nil }

func (f *fakeProcessorManager) SetDefaultProcessor(p driver.Processor) error {
	if f.err != nil {
		return f.err
	}
	f.defaultProcessor = p
	return nil
}

func (*fakeProcessorManager) AddChannelProcessor(string, string, driver.Processor) error {
	return nil
}

func (*fakeProcessorManager) ProcessByID(context.Context, string, string) error { return nil }

// configWithTwoGenericNetworks builds a *core.Config with two networks both using generic driver.
func configWithTwoGenericNetworks(t *testing.T) *core.Config {
	t.Helper()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  net1:
    default: true
    driver: generic
  net2:
    driver: generic
`))
	require.NoError(t, err)
	cfg, err := core.NewConfig(p)
	require.NoError(t, err)
	return cfg
}

// ---------------------------------------------------------------------------
// registerDefaultProcessors tests
// ---------------------------------------------------------------------------

// processTx is a transaction on a channel, handed to a state processor.
type processTx struct{ channel string }

func (*processTx) Network() string                           { return "" }
func (tx *processTx) Channel() string                        { return tx.channel }
func (*processTx) ID() string                                { return "tx" }
func (*processTx) FunctionAndParameters() (string, []string) { return "", nil }

// netWithProcessor is a fake Fabric network whose channel lookups fail, so the state processor
// set on it records which network it asks.
type netWithProcessor struct {
	fns *endorsermock.FabricNetworkService
	pm  *fakeProcessorManager
}

func newNetWithProcessor(name string) *netWithProcessor {
	n := &netWithProcessor{fns: &endorsermock.FabricNetworkService{}, pm: &fakeProcessorManager{}}
	n.fns.NameReturns(name)
	n.fns.ProcessorManagerReturns(n.pm)
	n.fns.ChannelReturns(nil, errors.New("no channel"))
	return n
}

// requireOwnProcessor asserts that the network has a default processor and that the processor
// looks up channels on that network.
func requireOwnProcessor(t *testing.T, name string, n *netWithProcessor) {
	t.Helper()
	require.NotNil(t, n.pm.defaultProcessor, name)
	err := n.pm.defaultProcessor.Process(nil, &processTx{channel: "ch-" + name}, nil, "ns")
	require.ErrorContains(t, err, "failed getting channel [ch-"+name+"]", name)
	require.Equal(t, 1, n.fns.ChannelCallCount(), "the processor of %s asks %s", name, name)
	require.Equal(t, "ch-"+name, n.fns.ChannelArgsForCall(0))
}

// registerOn runs registerDefaultProcessors on cfg; nets are the networks the provider knows.
func registerOn(t *testing.T, cfg *core.Config, nets map[string]*netWithProcessor) error {
	t.Helper()
	fnsp := &endorsermock.FabricNetworkServiceProvider{}
	fnsp.FabricNetworkServiceStub = func(id string) (driver.FabricNetworkService, error) {
		if id == "" {
			id = cfg.DefaultName()
		}
		if n, ok := nets[id]; ok {
			return n.fns, nil
		}
		return nil, errors.New("unknown network")
	}
	return registerDefaultProcessors(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: fabric.NewNetworkServiceProvider(fnsp, nil),
	})
}

// A node that starts with no Fabric networks, and adds them at runtime, registers nothing.
func TestRegisterDefaultProcessors_NoNetworks(t *testing.T) {
	t.Parallel()
	require.NoError(t, registerOn(t, emptyConfig(t), nil))
}

// The default processor of each network looks up channels on that network, not on the default one.
func TestRegisterDefaultProcessors_EachNetworkOnItsOwnFNS(t *testing.T) {
	t.Parallel()
	nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1"), "net2": newNetWithProcessor("net2")}
	require.NoError(t, registerOn(t, configWithTwoGenericNetworks(t), nets))

	for name, n := range nets {
		requireOwnProcessor(t, name, n)
	}
}

// A network gets a default processor whatever its driver, including when it differs from the
// driver of the default network.
func TestRegisterDefaultProcessors_NetworkWithOtherDriverThanDefault(t *testing.T) {
	t.Parallel()
	nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1"), "net2": newNetWithProcessor("net2")}
	require.NoError(t, registerOn(t, configWithMultipleNetworks(t), nets))

	for name, n := range nets {
		requireOwnProcessor(t, name, n)
	}
}

// A network that names no driver, and is built by whichever driver accepts it, gets a default
// processor.
func TestRegisterDefaultProcessors_NetworkWithoutDriver(t *testing.T) {
	t.Parallel()
	p, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  net1:
    default: true
`))
	require.NoError(t, err)
	cfg, err := core.NewConfig(p)
	require.NoError(t, err)
	c, err := cfg.Config("net1")
	require.NoError(t, err)
	require.Empty(t, c.Driver)

	nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1")}
	require.NoError(t, registerOn(t, cfg, nets))
	requireOwnProcessor(t, "net1", nets["net1"])
}

// A network whose FNS cannot be built fails the registration, and names that network.
func TestRegisterDefaultProcessors_FNSError(t *testing.T) {
	t.Parallel()
	nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1")}
	err := registerOn(t, configWithTwoGenericNetworks(t), nets)
	require.ErrorContains(t, err, "could not find FNS [net2]")
}

func TestRegisterDefaultProcessors_SetDefaultProcessorError(t *testing.T) {
	t.Parallel()
	n := newNetWithProcessor("testnet")
	n.pm.err = errors.New("set-processor-error")
	err := registerOn(t, configWithNetwork(t), map[string]*netWithProcessor{"testnet": n})
	require.ErrorContains(t, err, "failed setting state processor for fabric network [testnet]: set-processor-error")
}

// ---------------------------------------------------------------------------
// registerRWSetLoaderHandlerProviders tests
// ---------------------------------------------------------------------------

// newBase returns the base SDK of a node whose registry holds cfg.
func newBase(t *testing.T, c *dig.Container, cfg *viewconfig.Provider) fscsdk.SDK {
	t.Helper()
	r := view.NewServiceProvider()
	require.NoError(t, r.RegisterService(cfg))
	return fscsdk.NewBase(c, r)
}
