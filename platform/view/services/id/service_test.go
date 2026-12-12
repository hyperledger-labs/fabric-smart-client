/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package id_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/kms/file"
	iviewmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/mock"
)

type fakeEndpointService struct {
	identity view.Identity
	err      error
	label    string
}

func (f *fakeEndpointService) GetIdentity(label string, _ []byte) (view.Identity, error) {
	f.label = label
	return f.identity, f.err
}

type fakeServiceProvider struct {
	service any
	err     error
}

func (f *fakeServiceProvider) GetService(any) (any, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.service, nil
}

func TestLoad(t *testing.T) {
	t.Parallel()
	cfg := &iviewmock.KMSConfig{}
	cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
	cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
	cfg.GetStringSliceReturnsOnCall(0, []string{
		"./testdata/client/client.pem",
	})
	cfg.TranslatePathReturnsOnCall(0, "./testdata/client/client.pem")
	sigService := &mock.SigService{}

	idService, err := id.NewService(cfg, sigService, nil, &file.Driver{})
	require.NoError(t, err, "failed loading identities")

	raw, err := id.LoadIdentity("./testdata/default/signcerts/default.pem")
	require.NoError(t, err)
	require.Equal(t, raw, []byte(idService.DefaultIdentity()))

	raw, err = id.LoadIdentity("./testdata/client/client.pem")
	require.NoError(t, err)
	require.Len(t, idService.Clients(), 1)
	require.Equal(t, raw, []byte(idService.Clients()[0]))
}

// An allowlist entry that does not load fails NewProvider instead of silently locking that
// caller out.
func TestLoadClientIdentitiesFailsOnBadCert(t *testing.T) {
	t.Parallel()
	cfg := &iviewmock.KMSConfig{}
	cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
	cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
	cfg.GetStringSliceReturns([]string{"./testdata/client/missing.pem"})
	cfg.TranslatePathReturns("./testdata/client/missing.pem")

	_, err := id.NewService(cfg, &mock.SigService{}, nil, &file.Driver{})
	require.ErrorContains(t, err, "missing.pem")
	require.Equal(t, "fsc.view.remote.clients", cfg.GetStringSliceArgsForCall(0))
}

func TestNewServiceFailurePaths(t *testing.T) {
	t.Parallel()

	t.Run("default identity load fails", func(t *testing.T) {
		t.Parallel()
		cfg := &iviewmock.KMSConfig{}
		cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/missing.pem")
		cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
		cfg.GetStringSliceReturns([]string{})
		sigService := &mock.SigService{}

		_, err := id.NewService(cfg, sigService, nil, &file.Driver{})
		require.ErrorContains(t, err, "failed loading identities")
		require.ErrorContains(t, err, "failed loading default identity")
	})

	t.Run("register signer fails", func(t *testing.T) {
		t.Parallel()
		cfg := &iviewmock.KMSConfig{}
		cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
		cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
		cfg.GetStringSliceReturns([]string{})
		sigService := &mock.SigService{}
		sigService.RegisterSignerReturns(errors.New("register-failed"))

		_, err := id.NewService(cfg, sigService, nil, &file.Driver{})
		require.ErrorContains(t, err, "failed loading identities")
		require.ErrorContains(t, err, "failed registering default identity signer")
	})
}

func TestServiceIdentity(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		cfg := &iviewmock.KMSConfig{}
		cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
		cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
		cfg.GetStringSliceReturns([]string{})
		sigService := &mock.SigService{}
		endpoint := &fakeEndpointService{identity: view.Identity([]byte("alice-id"))}

		idService, err := id.NewService(cfg, sigService, endpoint, &file.Driver{})
		require.NoError(t, err)

		got := idService.Identity("alice")
		require.Equal(t, view.Identity([]byte("alice-id")), got)
		require.Equal(t, "alice", endpoint.label)
	})

	t.Run("failure returns nil", func(t *testing.T) {
		t.Parallel()
		cfg := &iviewmock.KMSConfig{}
		cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
		cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
		cfg.GetStringSliceReturns([]string{})
		sigService := &mock.SigService{}
		endpoint := &fakeEndpointService{err: errors.New("lookup-failed")}

		idService, err := id.NewService(cfg, sigService, endpoint, &file.Driver{})
		require.NoError(t, err)

		got := idService.Identity("bob")
		require.Nil(t, got)
		require.Equal(t, "bob", endpoint.label)
	})
}

func TestServiceIdentity_UnknownLabelLogsAtDebug(t *testing.T) { //nolint:paralleltest // swaps the package logger
	cfg := &iviewmock.KMSConfig{}
	cfg.GetPathReturnsOnCall(0, "./testdata/default/signcerts/default.pem")
	cfg.GetPathReturnsOnCall(1, "./testdata/default/keystore/priv_sk")
	cfg.GetStringSliceReturns([]string{})
	endpoint := &fakeEndpointService{err: errors.New("lookup-failed")}
	idService, err := id.NewService(cfg, &mock.SigService{}, endpoint, &file.Driver{})
	require.NoError(t, err)
	logs := id.RecordLogs(t)

	require.Nil(t, idService.Identity("bob"))
	require.Len(t, logs.Entries(), 1)
	require.Contains(t, logs.Entries()[0], "-> DEBU ")
	require.Contains(t, logs.Entries()[0], `no identity for label "bob"`)
}

func TestGetService(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		expected := &id.Service{}
		got, err := id.GetService(&fakeServiceProvider{service: expected})
		require.NoError(t, err)
		require.Same(t, expected, got)
	})

	t.Run("provider error", func(t *testing.T) {
		t.Parallel()
		_, err := id.GetService(&fakeServiceProvider{err: errors.New("service-missing")})
		require.ErrorContains(t, err, "service-missing")
	})
}
