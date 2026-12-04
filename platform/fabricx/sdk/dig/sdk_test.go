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

	fabric "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/core/finality"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	sdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	viewconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

type failingSDK struct {
	fscsdk.SDK
	installErr error
	startErr   error
}

func (f *failingSDK) Install() error {
	if f.installErr != nil {
		return f.installErr
	}
	return f.SDK.Install()
}

func (f *failingSDK) Start(ctx context.Context) error {
	if f.startErr != nil {
		return f.startErr
	}
	return f.SDK.Start(ctx)
}

func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdk.DryRunWiring(func(sdk fscsdk.SDK) *SDK { return NewFrom(fabric.NewFrom(sdk)) }, sdk.WithBool("fabric.enabled", true)))
}

func TestWiring_Disabled(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdk.DryRunWiring(func(sdk fscsdk.SDK) *SDK { return NewFrom(fabric.NewFrom(sdk)) }, sdk.WithBool("fabric.enabled", false)))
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

func TestSDK_Install_FabricDisabled(t *testing.T) {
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
}

func TestSDK_Install_ParentError(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	baseSDK := newBase(t, dig.New(), cfgProvider)
	parentErr := errors.New("parent-install-failed")
	s := NewFrom(&failingSDK{SDK: baseSDK, installErr: parentErr})
	assert.True(t, s.FabricEnabled())

	err = s.Install()
	require.ErrorIs(t, err, parentErr)
}

func TestSDK_Start_FabricDisabled(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: false
`))
	require.NoError(t, err)
	baseSDK := newBase(t, dig.New(), cfgProvider)
	s := NewFrom(baseSDK)
	assert.False(t, s.FabricEnabled())

	require.NoError(t, s.Start(t.Context()))
}

func TestSDK_Start_MissingDependencies(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)
	baseSDK := newBase(t, dig.New(), cfgProvider)
	s := NewFrom(baseSDK)
	assert.True(t, s.FabricEnabled())

	err = s.Start(t.Context())
	require.ErrorContains(t, err, "missing")
}

func TestSDK_Start_Success(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)

	finalityProvider := finality.NewListenerManagerProvider(nil, nil, nil)

	c := dig.New()
	require.NoError(t, c.Provide(func() *finality.Provider { return finalityProvider }))

	baseSDK := newBase(t, c, cfgProvider)
	s := NewFrom(baseSDK)
	assert.True(t, s.FabricEnabled())

	require.NoError(t, s.Start(t.Context()))
}

func TestSDK_Start_ParentError(t *testing.T) {
	t.Parallel()
	cfgProvider, err := (&viewconfig.Provider{}).ProvideFromRaw([]byte(`
fabric:
  enabled: true
`))
	require.NoError(t, err)

	finalityProvider := finality.NewListenerManagerProvider(nil, nil, nil)

	c := dig.New()
	require.NoError(t, c.Provide(func() *finality.Provider { return finalityProvider }))

	baseSDK := newBase(t, c, cfgProvider)
	parentErr := errors.New("parent-start-failed")
	s := NewFrom(&failingSDK{SDK: baseSDK, startErr: parentErr})
	assert.True(t, s.FabricEnabled())

	err = s.Start(t.Context())
	require.ErrorIs(t, err, parentErr)
}

// newBase returns the base SDK of a node whose registry holds cfg.
func newBase(t *testing.T, c *dig.Container, cfg *viewconfig.Provider) fscsdk.SDK {
	t.Helper()
	r := view.NewServiceProvider()
	require.NoError(t, r.RegisterService(cfg))
	return fscsdk.NewBase(c, r)
}
