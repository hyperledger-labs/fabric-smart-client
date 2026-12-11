/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	fvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault/vaulttest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

type fabricArtifactsProvider struct {
	removeNils func([]driver.VaultRead) []driver.VaultRead
}

func (p *fabricArtifactsProvider) RemoveNils(items []driver.VaultRead) []driver.VaultRead {
	return p.removeNils(items)
}

func (*fabricArtifactsProvider) NewCachedVault(ddb fstore.VaultStore) (*Vault, error) {
	return NewVault(fvault.NewCachedVault(ddb, 100), &disabled.Provider{}, &noop.TracerProvider{}), nil
}

func (*fabricArtifactsProvider) NewNonCachedVault(ddb fstore.VaultStore) (*Vault, error) {
	return NewVault(fvault.NewCachedVault(ddb, 0), &disabled.Provider{}, &noop.TracerProvider{}), nil
}

func (*fabricArtifactsProvider) NewMarshaller() Marshaller {
	return &marshaller{}
}

func TestFabricMemory(t *testing.T) {
	t.Parallel()
	ap := &fabricArtifactsProvider{
		removeNils: func(items []driver.VaultRead) []driver.VaultRead { return items },
	}
	for _, c := range SingleDBCases {
		ddb, err := vaulttest.OpenMemoryVault(t.Context(), "fabric-"+c.Name)
		require.NoError(t, err)
		t.Run(c.Name, func(xt *testing.T) {
			defer func() { _ = ddb.Close() }()
			c.Fn(xt, ddb, ap)
		})
	}

	for _, c := range DoubleDBCases {
		db1, err := vaulttest.OpenMemoryVault(t.Context(), "fabric-"+c.Name)
		require.NoError(t, err)
		db2, err := vaulttest.OpenMemoryVault(t.Context(), "fabric-"+c.Name)
		require.NoError(t, err)
		t.Run(c.Name, func(xt *testing.T) {
			xt.Parallel()
			defer func() { _ = db1.Close() }()
			defer func() { _ = db2.Close() }()
			c.Fn(xt, db1, db2, ap)
		})
	}
}

func TestFabricSqlite(t *testing.T) {
	t.Parallel()
	ap := &fabricArtifactsProvider{
		removeNils: func(items []driver.VaultRead) []driver.VaultRead {
			return slices.DeleteFunc(items, func(e driver.VaultRead) bool { return e.Raw == nil }) //nolint:govet
		},
	}
	for _, c := range SingleDBCases {
		ddb, err := vaulttest.OpenSqliteVault(t.Context(), "node1", t.TempDir())
		require.NoError(t, err)
		t.Run(c.Name, func(xt *testing.T) {
			defer func() { _ = ddb.Close() }()
			c.Fn(xt, ddb, ap)
		})
	}

	for _, c := range DoubleDBCases {
		db1, err := vaulttest.OpenSqliteVault(t.Context(), "node1", t.TempDir())
		require.NoError(t, err)
		db2, err := vaulttest.OpenSqliteVault(t.Context(), "node2", t.TempDir())
		require.NoError(t, err)
		t.Run(c.Name, func(xt *testing.T) {
			xt.Parallel()
			defer func() { _ = db1.Close() }()
			defer func() { _ = db2.Close() }()
			c.Fn(xt, db1, db2, ap)
		})
	}
}

func TestFabricPostgres(t *testing.T) {
	t.Parallel()
	ap := &fabricArtifactsProvider{
		removeNils: func(items []driver.VaultRead) []driver.VaultRead {
			return slices.DeleteFunc(items, func(e driver.VaultRead) bool { return e.Raw == nil }) //nolint:govet
		},
	}
	for _, c := range SingleDBCases {
		t.Run(c.Name, func(xt *testing.T) {
			c.Fn(xt, vaulttest.OpenTestPostgresVault(xt), ap)
		})
	}

	for _, c := range DoubleDBCases {
		t.Run(c.Name, func(xt *testing.T) {
			xt.Parallel()
			c.Fn(xt, vaulttest.OpenTestPostgresVault(xt), vaulttest.OpenTestPostgresVault(xt), ap)
		})
	}
}
