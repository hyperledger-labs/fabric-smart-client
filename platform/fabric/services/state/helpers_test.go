/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// helpersProvider serves vs as the vault service and nsp as the fabric network service provider.
func helpersProvider(vs VaultProvider, nsp *fabric.NetworkServiceProvider) *mockServiceProvider {
	return &mockServiceProvider{getFn: func(v any) (any, error) {
		switch v {
		case reflect.TypeFor[VaultProvider]():
			return vs, nil
		case reflect.TypeFor[*fabric.NetworkServiceProvider]():
			return nsp, nil
		}
		return nil, errors.New("service missing")
	}}
}

func TestGetVault(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		v := &testCertificationVault{}
		vs := &testCertificationVaultProvider{vault: v}
		got, err := GetVault(helpersProvider(vs, recipientsNSP()))
		require.NoError(t, err)
		require.Same(t, v, got)
		require.Equal(t, "fns", vs.networkCalled)
		require.Equal(t, "ch", vs.channelCalled)
	})

	t.Run("vault service error", func(t *testing.T) {
		t.Parallel()
		_, err := GetVault(&mockServiceProvider{getFn: func(any) (any, error) { return nil, errors.New("no vault provider") }})
		require.EqualError(t, err, "failed getting service [state.VaultProvider]: no vault provider")
	})

	t.Run("default channel error", func(t *testing.T) {
		t.Parallel()
		nsp := fabric.NewNetworkServiceProvider(&testFabricDriverFNSProvider{fns: &testFabricDriverFNS{channelErr: errors.New("channel failed")}}, nil)
		vs := &testCertificationVaultProvider{}
		_, err := GetVault(helpersProvider(vs, nsp))
		require.ErrorContains(t, err, "channel failed")
		require.Empty(t, vs.networkCalled)
	})

	t.Run("vault error", func(t *testing.T) {
		t.Parallel()
		_, err := GetVault(helpersProvider(&testCertificationVaultProvider{err: errors.New("vault failed")}, recipientsNSP()))
		require.EqualError(t, err, "vault failed")
	})
}

func TestGetVaultForChannel(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		v := &testCertificationVault{}
		vs := &testCertificationVaultProvider{vault: v}
		got, err := GetVaultForChannel(helpersProvider(vs, recipientsNSP()), "other-ch")
		require.NoError(t, err)
		require.Same(t, v, got)
		require.Equal(t, "fns", vs.networkCalled)
		require.Equal(t, "other-ch", vs.channelCalled)
	})

	t.Run("vault service error", func(t *testing.T) {
		t.Parallel()
		_, err := GetVaultForChannel(&mockServiceProvider{getFn: func(any) (any, error) { return nil, errors.New("no vault provider") }}, "ch")
		require.EqualError(t, err, "failed getting service [state.VaultProvider]: no vault provider")
	})

	t.Run("fns error", func(t *testing.T) {
		t.Parallel()
		vs := &testCertificationVaultProvider{}
		_, err := GetVaultForChannel(helpersProvider(vs, failingNSP()), "ch")
		require.ErrorContains(t, err, "fns failed")
		require.Empty(t, vs.networkCalled)
	})

	t.Run("vault error", func(t *testing.T) {
		t.Parallel()
		_, err := GetVaultForChannel(helpersProvider(&testCertificationVaultProvider{err: errors.New("vault failed")}, recipientsNSP()), "ch")
		require.EqualError(t, err, "vault failed")
	})
}

// TestGetVaultProvider_RegisteredTwice checks that an application SDK that still registers the
// vault service, as one written for an older release does, leaves the lookup unchanged: the
// registry keeps both entries and returns the first.
func TestGetVaultProvider_RegisteredTwice(t *testing.T) {
	t.Parallel()
	registry := sdk.NewServiceRegistry()
	vs := &testCertificationVaultProvider{}
	require.NoError(t, registry.RegisterService(vs))
	require.NoError(t, registry.RegisterService(vs))

	got, err := getVaultProvider(registry)
	require.NoError(t, err)
	require.Same(t, vs, got)
}
