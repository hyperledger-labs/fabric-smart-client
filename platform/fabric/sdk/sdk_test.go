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

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/sdktest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), []vdriver.Module{&vsdk.Module{}, &Module{}}, sdktest.WithBool("fabric.enabled", true)))
}

func TestWiring_Disabled(t *testing.T) {
	t.Parallel()
	assert.NoError(t, sdktest.DryRunWiring(t.Context(), []vdriver.Module{&vsdk.Module{}, &Module{}}, sdktest.WithBool("fabric.enabled", false)))
}

func TestSDK_Lifecycle_FabricDisabled(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	s := compose(t, cs, &Module{})

	require.NoError(t, s.Install(t.Context()))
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
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	fnsProvider, err := fns.NewFSNProvider(cs, nil, nil)
	require.NoError(t, err)
	m := &Module{enabled: true, fnsProvider: fnsProvider}
	require.NoError(t, fnsProvider.Open(t.Context()), "Init opens the networks before PostStart")

	require.NoError(t, m.PostStart(t.Context(), dig.New()))

	// Stop stops fnsProvider once.
	require.NoError(t, m.Stop(context.Background()))
	require.Nil(t, m.fnsProvider)
	require.NoError(t, m.Stop(context.Background()))
}

// postStartCounter is a module that counts its PostStart calls.
type postStartCounter struct{ n int }

func (*postStartCounter) Install(*dig.Container, vdriver.ConfigService) error { return nil }
func (c *postStartCounter) PostStart(context.Context, *dig.Container) error {
	c.n++
	return nil
}

// With Fabric disabled, PostStart runs the PostStart of the module below once.
func TestSDK_PostStart_FabricDisabled_ForwardsOnce(t *testing.T) {
	t.Parallel()
	cfg, err := (&config.Service{}).ProvideFromRaw([]byte("fabric:\n  enabled: false\n"))
	require.NoError(t, err)
	below := &postStartCounter{}
	s := compose(t, cfg, below, &Module{})
	require.NoError(t, s.Install(t.Context()))
	require.NoError(t, s.PostStart(t.Context()))
	require.Equal(t, 1, below.n)
}

// With Fabric disabled, Install provides nothing, so the view SDK's store openers do not
// open the Fabric stores.
func TestSDK_Install_FabricDisabled_ProvidesNothing(t *testing.T) {
	t.Parallel()
	cfg, err := (&config.Service{}).ProvideFromRaw([]byte("fabric:\n  enabled: false\n"))
	require.NoError(t, err)
	s := compose(t, cfg, &Module{})
	c := s.Container()
	require.NoError(t, s.Install(t.Context()))
	require.Error(t, c.Invoke(func(*fns.FSNProvider) {}))
	require.Error(t, c.Invoke(func(vsdk.StoreOpenerEntry) {}))
}

// stopRecorder is a module that records its Stop.
type stopRecorder struct {
	stopped bool
	err     error
}

func (*stopRecorder) Install(*dig.Container, vdriver.ConfigService) error { return nil }

func (r *stopRecorder) Stop(context.Context) error {
	r.stopped = true
	return r.err
}

func TestSDK_Stop_StopsModuleBelow(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	below := &stopRecorder{err: errors.New("below failed")}
	s := compose(t, cs, below, &Module{})

	require.ErrorIs(t, s.Stop(t.Context()), below.err)
	require.True(t, below.stopped, "a module that never started still stops the module below")
}

func TestModule_PostStart_StartError(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  badnet:
    driver: non-existent-driver
`))
	require.NoError(t, err)
	fnsProvider, err := fns.NewFSNProvider(cs, nil, nil)
	require.NoError(t, err)
	m := &Module{enabled: true, fnsProvider: fnsProvider}

	require.ErrorContains(t, m.PostStart(t.Context(), dig.New()), "failed starting fabric network service provider")
}

// stopRecordingDriver hands out one network service, which records whether it was closed.
type stopRecordingDriver struct{ nw *stopRecordingFNS }

func (d *stopRecordingDriver) New(context.Context, string, bool) (driver.FabricNetworkService, error) {
	return d.nw, nil
}

type stopRecordingFNS struct {
	driver.FabricNetworkService
	cs      *fdrivermock.ConfigService
	openErr error
	closed  bool
}

func (f *stopRecordingFNS) Open(context.Context, string) error  { return f.openErr }
func (f *stopRecordingFNS) ConfigService() driver.ConfigService { return f.cs }
func (f *stopRecordingFNS) Close() error                        { f.closed = true; return nil }

// A node that fails to start after the Fabric module's Init, or in it, calls Stop, which closes
// the channels Init opened although PostStart never ran. Init sets fnsProvider before it opens
// the first channel, as the test does.
func TestModule_Stop_AfterInitOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		openErr error
	}{
		{name: "Init succeeded"},
		{name: "Init failed opening a channel", openErr: errors.New("open exploded")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: stub
`))
			require.NoError(t, err)
			nw := &stopRecordingFNS{cs: &fdrivermock.ConfigService{}, openErr: tc.openErr}
			nw.cs.ChannelIDsReturns([]string{"ch"})
			fnsProvider, err := fns.NewFSNProvider(cs, []fns.NamedDriver{{Name: "stub", Driver: &stopRecordingDriver{nw: nw}}}, nil)
			require.NoError(t, err)
			m := &Module{enabled: true, fnsProvider: fnsProvider}
			if err := fnsProvider.Open(t.Context()); tc.openErr != nil {
				require.ErrorIs(t, err, tc.openErr)
			} else {
				require.NoError(t, err)
			}

			require.NoError(t, m.Stop(t.Context()))
			require.True(t, nw.closed, "Stop closes the networks Init opened")
		})
	}
}

// configWithNetwork builds a *fns.Config that has a network named "testnet" with driver "generic".
func configWithNetwork(t *testing.T) *fns.Config {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  testnet:
    default: true
    driver: generic
`))
	require.NoError(t, err)
	cfg, err := fns.NewConfig(cs)
	require.NoError(t, err)
	require.Equal(t, []string{"testnet"}, cfg.Names())
	return cfg
}

// emptyConfig builds a *fns.Config with no Fabric networks.
func emptyConfig(t *testing.T) *fns.Config {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	cfg, err := fns.NewConfig(cs)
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

func (*fakeProcessorManager) ProcessByID(context.Context, string, string) error { return nil }

// configWithTwoGenericNetworks builds a *fns.Config with two networks both using generic driver.
func configWithTwoGenericNetworks(t *testing.T) *fns.Config {
	t.Helper()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  net1:
    default: true
    driver: generic
  net2:
    driver: generic
`))
	require.NoError(t, err)
	cfg, err := fns.NewConfig(cs)
	require.NoError(t, err)
	return cfg
}

// ---------------------------------------------------------------------------
// setDefaultProcessor tests
// ---------------------------------------------------------------------------

// processTx is a transaction on a channel, handed to a state processor.
type processTx struct{ channel string }

func (*processTx) Network() string                           { return "" }
func (tx *processTx) Channel() string                        { return tx.channel }
func (*processTx) ID() string                                { return "tx" }
func (*processTx) FunctionAndParameters() (string, []string) { return "", nil }

// netWithProcessor is a fake Fabric network whose channel lookups fail and are recorded, so a
// test can tell which network a state processor asks.
type netWithProcessor struct {
	fns *fdrivermock.FabricNetworkService
	pm  *fakeProcessorManager
}

func newNetWithProcessor(name string) *netWithProcessor {
	n := &netWithProcessor{fns: &fdrivermock.FabricNetworkService{}, pm: &fakeProcessorManager{}}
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
	err := n.pm.defaultProcessor.Process(t.Context(), nil, &processTx{channel: "ch-" + name}, nil, "ns")
	require.ErrorContains(t, err, "failed getting channel [ch-"+name+"]", name)
	require.Equal(t, 1, n.fns.ChannelCallCount(), "the processor of %s asks %s", name, name)
	require.Equal(t, "ch-"+name, n.fns.ChannelArgsForCall(0))
}

// registerOn runs setDefaultProcessor on every network of cfg, as the network provider's setup
// does when it starts them; nets are the networks the provider knows.
func registerOn(t *testing.T, cfg *fns.Config, nets map[string]*netWithProcessor) error {
	t.Helper()
	fnsp := &fdrivermock.FabricNetworkServiceProvider{}
	fnsp.FabricNetworkServiceStub = func(id string) (driver.FabricNetworkService, error) {
		if id == "" {
			id = cfg.DefaultName()
		}
		if n, ok := nets[id]; ok {
			return n.fns, nil
		}
		return nil, errors.New("unknown network")
	}
	nsp := fabric.NewNetworkServiceProvider(fnsp, nil)
	for _, name := range cfg.Names() {
		if err := setDefaultProcessor(nsp, name); err != nil {
			return err
		}
	}
	return nil
}

// A node that starts with no Fabric networks, and adds them at runtime, registers nothing.
func TestRegisterDefaultProcessors_NoNetworks(t *testing.T) {
	t.Parallel()
	require.NoError(t, registerOn(t, emptyConfig(t), nil))
}

// The default processor of each network looks up channels on that network, not on the default
// one, whatever the network's driver: the same as the default network's, another one, or none.
func TestRegisterDefaultProcessors_EachNetworkOnItsOwnFNS(t *testing.T) {
	t.Parallel()
	for name, yaml := range map[string]string{
		"same driver": `
fabric:
  enabled: true
  net1:
    default: true
    driver: generic
  net2:
    driver: generic
`,
		"other driver": `
fabric:
  enabled: true
  net1:
    default: true
    driver: generic
  net2:
    driver: other
`,
		"no driver": `
fabric:
  enabled: true
  net1:
    default: true
  net2: {}
`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cs, err := (&config.Service{}).ProvideFromRaw([]byte(yaml))
			require.NoError(t, err)
			cfg, err := fns.NewConfig(cs)
			require.NoError(t, err)
			require.ElementsMatch(t, []string{"net1", "net2"}, cfg.Names())

			nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1"), "net2": newNetWithProcessor("net2")}
			require.NoError(t, registerOn(t, cfg, nets))
			for net, n := range nets {
				requireOwnProcessor(t, net, n)
			}
		})
	}
}

// A network whose FNS cannot be built fails the registration, and names that network.
func TestRegisterDefaultProcessors_FNSError(t *testing.T) {
	t.Parallel()
	nets := map[string]*netWithProcessor{"net1": newNetWithProcessor("net1")}
	err := registerOn(t, configWithTwoGenericNetworks(t), nets)
	require.ErrorContains(t, err, "failed getting fabric network [net2]")
}

// A failing SetDefaultProcessor fails the registration and names the network.
func TestRegisterDefaultProcessors_SetDefaultProcessorError(t *testing.T) {
	t.Parallel()
	n := newNetWithProcessor("testnet")
	n.pm.err = errors.New("set-processor-error")
	err := registerOn(t, configWithNetwork(t), map[string]*netWithProcessor{"testnet": n})
	require.ErrorContains(t, err, "failed setting state processor for fabric network [testnet]: set-processor-error")
}

// ---------------------------------------------------------------------------
// read-write set payload handler tests
// ---------------------------------------------------------------------------

// compose returns the SDK of mods on a node whose registry holds cfg.
func compose(t *testing.T, cfg *config.Service, mods ...vdriver.Module) vdriver.SDK {
	t.Helper()
	r := vsdk.NewServiceRegistry()
	require.NoError(t, r.RegisterService(cfg))
	return vsdk.Compose(r, mods...)
}
