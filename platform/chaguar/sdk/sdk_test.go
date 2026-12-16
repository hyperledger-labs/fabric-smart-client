/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality"
	fsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/sdktest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// failingModule is a module whose Install or Start fails with the error set.
type failingModule struct {
	installErr error
	startErr   error
}

func (f *failingModule) Install(*dig.Container, driver.ConfigService) error { return f.installErr }
func (f *failingModule) Start(context.Context, *dig.Container) error        { return f.startErr }

// modules returns a node's modules; a module keeps state, so each stack gets its own.
func modules() []driver.Module {
	return []driver.Module{&vsdk.Module{}, &fsdk.Module{}, &Module{}}
}

func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), modules(), sdktest.WithBool("fabric.enabled", true)))
}

func TestWiring_Disabled(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), modules(), sdktest.WithBool("fabric.enabled", false)))
}

func TestSDK_Install_FabricDisabled(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	require.NoError(t, compose(t, cs, &Module{}).Install(t.Context()))
}

// A network configured with driver fabricx, the name of the Chaguar driver up to v0.31, fails
// the node at Install and names the driver to set.
func TestSDK_Install_RetiredDriver(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
  current:
    driver: chaguar
  old:
    driver: fabricx
`))
	require.NoError(t, err)
	require.EqualError(t, compose(t, cs, &Module{}).Install(t.Context()), "fabric network [old]: driver [fabricx] is no longer supported; set driver: chaguar")
}

func TestSDK_Install_BelowError(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	belowErr := errors.New("below-install-failed")
	s := compose(t, cs, &failingModule{installErr: belowErr}, &Module{})
	require.ErrorIs(t, s.Install(t.Context()), belowErr)
}

func TestSDK_Start_FabricDisabled(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	s := compose(t, cs, &Module{})
	require.NoError(t, s.Install(t.Context()))
	require.NoError(t, s.Start(t.Context()))
}

func TestModule_Start_MissingDependencies(t *testing.T) {
	t.Parallel()
	err := (&Module{enabled: true}).Start(t.Context(), dig.New())
	require.ErrorContains(t, err, "missing")
}

func TestModule_Start_Success(t *testing.T) {
	t.Parallel()
	c := dig.New()
	require.NoError(t, c.Provide(func() *finality.Provider { return finality.NewProvider(nil, nil, nil) }))
	require.NoError(t, (&Module{enabled: true}).Start(t.Context(), c))
}

// The module starts before the module below it, and a failure of that module's Start is
// returned.
func TestSDK_Start_BelowError(t *testing.T) {
	t.Parallel()
	cs, err := (&config.Service{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	belowErr := errors.New("below-start-failed")
	s := compose(t, cs, &failingModule{startErr: belowErr}, &Module{enabled: true})
	require.NoError(t, s.Container().Provide(func() *finality.Provider { return finality.NewProvider(nil, nil, nil) }))
	require.ErrorIs(t, s.Start(t.Context()), belowErr)
}

// compose returns the SDK of mods on a node whose registry holds cfg.
func compose(t *testing.T, cfg *config.Service, mods ...driver.Module) driver.SDK {
	t.Helper()
	r := vsdk.NewServiceRegistry()
	require.NoError(t, r.RegisterService(cfg))
	return vsdk.Compose(r, mods...)
}
