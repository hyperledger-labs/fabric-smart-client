/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endpoint

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/endpoint/fake"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestResolverGetIdentity_WithIdentityGetter(t *testing.T) {
	t.Parallel()

	r := &Resolver{
		IdentityGetter: func() (view.Identity, []byte, error) {
			return view.Identity("from-getter"), []byte("ignored-info"), nil
		},
	}

	id, err := r.GetIdentity()
	require.NoError(t, err)
	require.Equal(t, view.Identity("from-getter"), id)
}

func TestResolverGetIdentity_WithoutIdentityGetter(t *testing.T) {
	t.Parallel()

	r := &Resolver{Id: []byte("from-id")}
	id, err := r.GetIdentity()
	require.NoError(t, err)
	require.Equal(t, view.Identity("from-id"), id)
}

func TestNewResolverService_AddPublicKeyExtractorError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("extractor registration failed")
	cfg := &fake.Config{}
	backend := &fake.ResolverServiceBackend{
		AddPublicKeyExtractorErr: expectedErr,
	}

	service, err := NewResolverService(cfg, backend)
	require.ErrorIs(t, err, expectedErr)
	require.Nil(t, service)
	require.Equal(t, 1, backend.AddPublicKeyCalls)
}

func TestResolverServiceLoadResolvers_ConfigError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("resolvers not available")
	cfg := &fake.Config{ResolveErr: expectedErr}
	backend := &fake.ResolverServiceBackend{}
	service, err := NewResolverService(cfg, backend)
	require.NoError(t, err)

	err = service.LoadResolvers(t.Context())
	require.ErrorIs(t, err, expectedErr)
	require.Empty(t, backend.AddCalls)
}

func TestResolverServiceLoadResolvers_StatError(t *testing.T) {
	t.Parallel()

	cfg := &fake.Config{
		ResolversList: []config.Resolver{
			{
				Name: "alice",
				Identity: config.MSP{
					MSPID: "apple",
					Path:  "/path/does/not/exist",
				},
			},
		},
	}
	backend := &fake.ResolverServiceBackend{}
	service, err := NewResolverService(cfg, backend)
	require.NoError(t, err)

	err = service.LoadResolvers(t.Context())
	require.ErrorContains(t, err, "endpoint.resolvers[0] [alice]: failed to stat identity.path [/path/does/not/exist]")
	require.Empty(t, backend.AddCalls)
}

func TestResolverServiceLoadResolvers_MissingNameOrPath(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		resolver config.Resolver
		wantErr  string
	}{
		{"missing name", config.Resolver{Identity: config.MSP{MSPID: "apple", Path: "msp"}}, "endpoint.resolvers[0]: name is required"},
		{"missing identity path", config.Resolver{Name: "alice", Identity: config.MSP{MSPID: "apple"}}, "endpoint.resolvers[0] [alice]: identity.path is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			backend := &fake.ResolverServiceBackend{}
			service, err := NewResolverService(&fake.Config{ResolversList: []config.Resolver{tc.resolver}}, backend)
			require.NoError(t, err)
			require.EqualError(t, service.LoadResolvers(t.Context()), tc.wantErr)
			require.Empty(t, backend.AddCalls)
		})
	}
}

func TestResolverServiceLoadResolvers_AddResolverError(t *testing.T) {
	t.Parallel()

	certPath := filepath.Join("..", "identity", "x509", "testdata", "msp", "signcerts", "auditor.org1.example.com-cert.pem")
	cfg := &fake.Config{
		ResolversList: []config.Resolver{
			{
				Name: "alice",
				Identity: config.MSP{
					MSPID: "apple",
					Path:  certPath,
				},
			},
		},
	}
	expectedErr := errors.New("add resolver failed")
	backend := &fake.ResolverServiceBackend{
		AddResolverErr: expectedErr,
	}
	service, err := NewResolverService(cfg, backend)
	require.NoError(t, err)

	err = service.LoadResolvers(t.Context())
	require.ErrorIs(t, err, expectedErr)
	require.ErrorContains(t, err, "endpoint.resolvers[0] [alice]: add resolver failed")
	require.Len(t, backend.AddCalls, 1)
}

func TestResolverServiceLoadResolvers_SuccessAndLookups(t *testing.T) {
	t.Parallel()

	mspPath := filepath.Join("..", "identity", "x509", "testdata", "msp")
	certPath := filepath.Join("..", "identity", "x509", "testdata", "msp", "signcerts", "auditor.org1.example.com-cert.pem")
	cfg := &fake.Config{
		ResolversList: []config.Resolver{
			{
				Name:    "alice",
				Domain:  "example.com",
				Aliases: []string{"a1"},
				Identity: config.MSP{
					MSPID: "apple",
					Path:  mspPath,
				},
				Addresses: map[string]string{"p2p": "127.0.0.1:1001"},
			},
			{
				Name:    "bob",
				Domain:  "example.com",
				Aliases: []string{"b1"},
				Identity: config.MSP{
					MSPID: "banana",
					Path:  certPath,
				},
				Addresses: map[string]string{"p2p": "127.0.0.1:1002"},
			},
		},
	}
	backend := &fake.ResolverServiceBackend{
		AddResolverFn: func(name, _ string, _ map[string]string, _ []string, _ []byte) (view.Identity, error) {
			return view.Identity("root-" + name), nil
		},
	}
	service, err := NewResolverService(cfg, backend)
	require.NoError(t, err)

	err = service.LoadResolvers(t.Context())
	require.NoError(t, err)
	require.Equal(t, 1, backend.AddPublicKeyCalls)
	require.Len(t, backend.AddCalls, 2)
	requireResolverLookups(t, cfg.ResolversList, backend.AddCalls, service)

	require.Nil(t, service.GetIdentity("unknown"))
}

func requireResolverLookups(t *testing.T, resolvers []config.Resolver, addCalls []fake.AddResolverCall, service *ResolverService) {
	t.Helper()

	callsByName := map[string]fake.AddResolverCall{}
	for _, call := range addCalls {
		callsByName[call.Name] = call
	}

	for _, resolver := range resolvers {
		call, ok := callsByName[resolver.Name]
		require.True(t, ok, "missing add resolver call for %s", resolver.Name)
		require.Equal(t, resolver.Domain, call.Domain)
		require.Equal(t, resolver.Addresses, call.Addresses)
		require.Equal(t, resolver.Aliases, call.Aliases)
		require.NotEmpty(t, call.ID)
		require.NotEmpty(t, call.RootID)

		expected := view.Identity(call.ID)
		require.Equal(t, expected, service.GetIdentity(resolver.Name))
		require.Equal(t, expected, service.GetIdentity(expected.UniqueID()))
		require.Equal(t, expected, service.GetIdentity(call.RootID.UniqueID()))

		for _, alias := range resolver.Aliases {
			require.Equal(t, expected, service.GetIdentity(alias))
		}
	}
}

// An empty label matches no resolver, even one without a name or with an empty alias, and
// the UniqueID placeholder of an empty RootID matches none either.
func TestResolverServiceGetIdentity_EmptyKeys(t *testing.T) {
	t.Parallel()

	service := &ResolverService{resolvers: []*Resolver{
		{Name: "", Aliases: []string{""}, Id: []byte("unnamed_id")},
		{Name: "bob", Id: []byte("bob_id"), RootID: view.Identity("bob_root")},
	}}

	require.Nil(t, service.GetIdentity(""))
	require.Nil(t, service.GetIdentity(view.Identity(nil).UniqueID()))

	require.Equal(t, view.Identity("unnamed_id"), service.GetIdentity(view.Identity("unnamed_id").UniqueID()))
	require.Equal(t, view.Identity("bob_id"), service.GetIdentity("bob"))
	require.Equal(t, view.Identity("bob_id"), service.GetIdentity(view.Identity("bob_root").UniqueID()))
}
