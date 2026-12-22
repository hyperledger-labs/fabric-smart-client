/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// The fakes below embed the driver interfaces and implement only the methods
// the code under test calls; any other call panics.

type fakeQueryExecutor struct {
	driver.QueryExecutor
	read *driver.VaultRead
	err  error
	done bool
}

func (f *fakeQueryExecutor) GetState(context.Context, vstore.Namespace, vstore.PKey) (*driver.VaultRead, error) {
	return f.read, f.err
}

func (f *fakeQueryExecutor) Done() error {
	f.done = true
	return nil
}

// fakeDriverVault also serves as the vault's storage.
type fakeDriverVault struct {
	driver.Vault
	qe  *fakeQueryExecutor
	err error
}

func (f *fakeDriverVault) NewQueryExecutor(context.Context) (driver.QueryExecutor, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.qe, nil
}

type fakeChannel struct {
	driver.Channel
	vault driver.Vault
}

func (*fakeChannel) Name() string                                          { return "ch" }
func (*fakeChannel) Committer() driver.Committer                           { return nil }
func (f *fakeChannel) Vault() driver.Vault                                 { return f.vault }
func (*fakeChannel) TransactionService() driver.EndorserTransactionService { return nil }
func (*fakeChannel) EnvelopeService() driver.EnvelopeService               { return nil }
func (*fakeChannel) MetadataService() driver.MetadataService               { return nil }

type fakeLocalMembership struct {
	driver.LocalMembership
}

func (*fakeLocalMembership) DefaultIdentity() view.Identity { return view.Identity("me-id") }

type fakeFNS struct {
	driver.FabricNetworkService
	channel    driver.Channel
	channelErr error
}

func (*fakeFNS) Name() string { return "net" }

func (f *fakeFNS) Channel(string) (driver.Channel, error) {
	return f.channel, f.channelErr
}

func (*fakeFNS) LocalMembership() driver.LocalMembership { return &fakeLocalMembership{} }

type fakeFNSProvider struct {
	driver.FabricNetworkServiceProvider
	fns driver.FabricNetworkService
	err error
}

func (f *fakeFNSProvider) FabricNetworkService(string) (driver.FabricNetworkService, error) {
	return f.fns, f.err
}

type noServices struct{}

func (noServices) GetService(any) (any, error) { return nil, errors.New("service missing") }

func TestVaultGetState(t *testing.T) {
	t.Parallel()

	type asset struct {
		Name string `json:"name"`
	}

	t.Run("query executor error", func(t *testing.T) {
		t.Parallel()
		expected := errors.New("qe failed")
		v := &vault{vaultStore: &fakeDriverVault{err: expected}}
		require.ErrorIs(t, v.GetState(t.Context(), "ns", "k", &asset{}), expected)
	})

	for _, tc := range []struct {
		name    string
		qe      *fakeQueryExecutor
		want    asset
		wantErr string
		wantIs  error
	}{
		{name: "success", qe: &fakeQueryExecutor{read: &driver.VaultRead{Raw: []byte(`{"name":"a1"}`)}}, want: asset{Name: "a1"}},
		{name: "get state error", qe: &fakeQueryExecutor{err: errors.New("get failed")}, wantErr: "get failed"},
		{name: "nil read", qe: &fakeQueryExecutor{}, wantErr: "id [k]", wantIs: state.ErrNotFound},
		{name: "empty value", qe: &fakeQueryExecutor{read: &driver.VaultRead{}}, wantErr: "id [k]", wantIs: state.ErrNotFound},
		{name: "malformed value", qe: &fakeQueryExecutor{read: &driver.VaultRead{Raw: []byte("{bad")}}, wantErr: "invalid character"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v := &vault{vaultStore: &fakeDriverVault{qe: tc.qe}}
			var got asset
			err := v.GetState(t.Context(), "ns", "k", &got)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				if tc.wantIs != nil {
					require.ErrorIs(t, err, tc.wantIs)
				}
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, got)
			}
			require.True(t, tc.qe.done, "query executor must be released")
		})
	}
}

func TestVaultGetStateCertificationTransactionError(t *testing.T) {
	t.Parallel()

	v := &vault{sp: noServices{}, network: "net", channel: "ch", localMembership: &fakeLocalMembership{}}
	_, err := v.GetStateCertification(t.Context(), "ns", "k")
	require.ErrorContains(t, err, "failed creating transaction [ns:k]")
}

func TestProviderVault(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		qe := &fakeQueryExecutor{read: &driver.VaultRead{Raw: []byte(`"v"`)}}
		fns := &fakeFNS{channel: &fakeChannel{vault: &fakeDriverVault{qe: qe}}}
		sp := noServices{}
		s := NewProvider(sp, fabric.NewNetworkServiceProvider(&fakeFNSProvider{fns: fns}, nil))

		// Names come from the resolved services, not from the arguments.
		sv, err := s.Vault("net-alias", "ch-alias")
		require.NoError(t, err)
		v, ok := sv.(*vault)
		require.True(t, ok)
		require.Equal(t, sp, v.sp)
		require.Equal(t, "net", v.network)
		require.Equal(t, "ch", v.channel)
		require.Equal(t, view.Identity("me-id"), v.localMembership.DefaultIdentity())

		// The vault store is the channel's vault.
		var got string
		require.NoError(t, sv.GetState(t.Context(), "ns", "k", &got))
		require.Equal(t, "v", got)
		require.True(t, qe.done)
	})

	t.Run("same vault for the same network and channel", func(t *testing.T) {
		t.Parallel()
		fns := &fakeFNS{channel: &fakeChannel{vault: &fakeDriverVault{}}}
		s := NewProvider(noServices{}, fabric.NewNetworkServiceProvider(&fakeFNSProvider{fns: fns}, nil))

		first, err := s.Vault("net", "ch")
		require.NoError(t, err)
		again, err := s.Vault("net", "ch")
		require.NoError(t, err)
		require.Same(t, first, again)
		other, err := s.Vault("net", "ch2")
		require.NoError(t, err)
		require.NotSame(t, first, other)
	})

	t.Run("a failed build is retried", func(t *testing.T) {
		t.Parallel()
		fns := &fakeFNS{channelErr: errors.New("channel failed")}
		s := NewProvider(noServices{}, fabric.NewNetworkServiceProvider(&fakeFNSProvider{fns: fns}, nil))
		_, err := s.Vault("net", "ch")
		require.Error(t, err)

		fns.channelErr = nil
		fns.channel = &fakeChannel{vault: &fakeDriverVault{}}
		_, err = s.Vault("net", "ch")
		require.NoError(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		t.Parallel()
		s := NewProvider(noServices{}, fabric.NewNetworkServiceProvider(&fakeFNSProvider{err: errors.New("fns failed")}, nil))
		_, err := s.Vault("net", "ch")
		require.ErrorContains(t, err, "fns failed")
	})

	t.Run("channel error", func(t *testing.T) {
		t.Parallel()
		fns := &fakeFNS{channelErr: errors.New("channel failed")}
		s := NewProvider(noServices{}, fabric.NewNetworkServiceProvider(&fakeFNSProvider{fns: fns}, nil))
		_, err := s.Vault("net", "ch")
		require.EqualError(t, err, "channel failed")
	})
}

// fromBytesState decodes itself with SetFromBytes, which is not JSON.
type fromBytesState struct{ raw string }

func (s *fromBytesState) SetFromBytes(raw []byte) error { s.raw = string(raw); return nil }

// GetState decodes a state.State with SetFromBytes instead of JSON.
func TestVaultGetStateUsesSetFromBytes(t *testing.T) {
	t.Parallel()
	qe := &fakeQueryExecutor{read: &driver.VaultRead{Raw: []byte("not json")}}
	v := &vault{vaultStore: &fakeDriverVault{qe: qe}}

	out := &fromBytesState{}
	require.NoError(t, v.GetState(t.Context(), "ns", "k", out))
	require.Equal(t, "not json", out.raw)
}
