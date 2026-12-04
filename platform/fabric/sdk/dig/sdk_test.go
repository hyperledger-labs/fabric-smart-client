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

// fakeConfigService is a minimal implementation of driver.ConfigService that only provides ChannelIDs.
type fakeConfigService struct {
	driver.ConfigService
	channelIDs []string
}

func (f *fakeConfigService) ChannelIDs() []string { return f.channelIDs }

// fakeDriverForFSN implements driver.Driver to inject a pre-built FNS into FSNProvider.
type fakeDriverForFSN struct {
	fns driver.FabricNetworkService
}

func (f *fakeDriverForFSN) New(string, bool) (driver.FabricNetworkService, error) {
	return f.fns, nil
}

// ---------------------------------------------------------------------------
// registerProcessorsForDrivers tests
// ---------------------------------------------------------------------------

// TestRegisterProcessorsForDrivers_NoOpOnEmptyConfig exercises registerProcessorsForDrivers
// directly (bypassing dig.DryRun, which never runs constructor bodies) to confirm it no-ops
// cleanly when the node started with zero Fabric networks configured (e.g. networks are only
// added later, at runtime, via core.FSNProvider.AddNetwork).
func TestRegisterProcessorsForDrivers_NoOpOnEmptyConfig(t *testing.T) {
	t.Parallel()
	cfg := emptyConfig(t)
	require.Empty(t, cfg.Names())

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig: cfg,
	})
	require.NoError(t, err)
}

// TestRegisterProcessorsForDrivers_WithNetwork exercises the happy path where the processor
// registration loops execute for a configured network. It uses a counterfeiter mock for the
// FNS provider and verifies that SetDefaultProcessor is called.
func TestRegisterProcessorsForDrivers_WithNetwork(t *testing.T) {
	t.Parallel()
	cfg := configWithNetwork(t)

	pm := &fakeProcessorManager{}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ProcessorManagerReturns(pm)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(_ string) (driver.FabricNetworkService, error) {
		return fnsMock, nil
	}
	fnspMock.DefaultNameReturns("testnet")
	fnspMock.NamesReturns([]string{"testnet"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers:                []core.NamedDriver{{Name: "generic"}},
	})
	require.NoError(t, err)
	require.NotNil(t, pm.defaultProcessor, "SetDefaultProcessor must have been called")
}

// TestRegisterProcessorsForDrivers_DriverMismatch exercises the loop over drivers when a driver
// does not match the default network's configured driver. The mismatching driver must be skipped
// via 'continue' so that any subsequent matching driver in the list is still processed.
func TestRegisterProcessorsForDrivers_DriverMismatch(t *testing.T) {
	t.Parallel()
	cfg := configWithNetwork(t)

	pm := &fakeProcessorManager{}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ProcessorManagerReturns(pm)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(_ string) (driver.FabricNetworkService, error) {
		return fnsMock, nil
	}
	fnspMock.DefaultNameReturns("testnet")
	fnspMock.NamesReturns([]string{"testnet"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers: []core.NamedDriver{
			{Name: "some-other-driver"},
			{Name: "generic"},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, pm.defaultProcessor, "subsequent matching driver must be registered even if prior driver mismatched")
}

// TestRegisterProcessorsForDrivers_NoDrivers exercises the case with no drivers at all.
func TestRegisterProcessorsForDrivers_NoDrivers(t *testing.T) {
	t.Parallel()
	cfg := configWithNetwork(t)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig: cfg,
		Drivers:    []core.NamedDriver{},
	})
	require.NoError(t, err)
}

func TestRegisterProcessorsForDrivers_DefaultFNSError(t *testing.T) {
	t.Parallel()
	cfg := configWithNetwork(t)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(_ string) (driver.FabricNetworkService, error) {
		return nil, errors.New("default-fns-error")
	}
	fnspMock.DefaultNameReturns("testnet")
	fnspMock.NamesReturns([]string{"testnet"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers:                []core.NamedDriver{{Name: "generic"}},
	})
	require.ErrorContains(t, err, "could not find default FNS")
}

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

func TestRegisterProcessorsForDrivers_NetworkFNSError(t *testing.T) {
	t.Parallel()
	cfg := configWithTwoGenericNetworks(t)

	pm := &fakeProcessorManager{}
	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("net1")
	fnsMock.ProcessorManagerReturns(pm)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(id string) (driver.FabricNetworkService, error) {
		if id == "" || id == "net1" {
			return fnsMock, nil
		}
		return nil, errors.New("network-fns-error")
	}
	fnspMock.DefaultNameReturns("net1")
	fnspMock.NamesReturns([]string{"net1", "net2"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers:                []core.NamedDriver{{Name: "generic"}},
	})
	require.ErrorContains(t, err, "could not find FNS [net2]")
}

func TestRegisterProcessorsForDrivers_SetDefaultProcessorError(t *testing.T) {
	t.Parallel()
	cfg := configWithNetwork(t)

	pm := &fakeProcessorManager{err: errors.New("set-processor-error")}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("testnet")
	fnsMock.ProcessorManagerReturns(pm)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(_ string) (driver.FabricNetworkService, error) {
		return fnsMock, nil
	}
	fnspMock.DefaultNameReturns("testnet")
	fnspMock.NamesReturns([]string{"testnet"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers:                []core.NamedDriver{{Name: "generic"}},
	})
	require.ErrorContains(t, err, "failed setting state processor for fabric network [testnet]")
}

func TestRegisterProcessorsForDrivers_MultiNetwork_SkipNonMatching(t *testing.T) {
	t.Parallel()
	cfg := configWithMultipleNetworks(t)

	pm := &fakeProcessorManager{}

	fnsMock := &endorsermock.FabricNetworkService{}
	fnsMock.NameReturns("net1")
	fnsMock.ProcessorManagerReturns(pm)

	fnspMock := &endorsermock.FabricNetworkServiceProvider{}
	fnspMock.FabricNetworkServiceStub = func(_ string) (driver.FabricNetworkService, error) {
		return fnsMock, nil
	}
	fnspMock.DefaultNameReturns("net1")
	fnspMock.NamesReturns([]string{"net1", "net2"})

	nsp := fabric.NewNetworkServiceProvider(fnspMock, nil)

	err := registerProcessorsForDrivers(struct {
		dig.In
		CoreConfig             *core.Config
		NetworkServiceProvider *fabric.NetworkServiceProvider
		Drivers                []core.NamedDriver `group:"fabric-platform-drivers"`
	}{
		CoreConfig:             cfg,
		NetworkServiceProvider: nsp,
		Drivers:                []core.NamedDriver{{Name: "generic"}},
	})
	require.NoError(t, err)
	assert.NotNil(t, pm.defaultProcessor)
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
