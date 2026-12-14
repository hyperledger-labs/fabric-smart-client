/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	vsqlite "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// Fabric allows digits in network and channel names, so the vault of channel ch1 on network
// net1 opens on every local driver, and a second channel gets its own tables.
func TestNewStore_DigitsInNetworkAndChannel(t *testing.T) {
	t.Parallel()

	for name, newDriver := range map[string]func(t *testing.T) multiplexed.Driver{
		"sqlite": func(t *testing.T) multiplexed.Driver {
			t.Helper()
			cp := storagetest.MockTypeConfig(sqlite.Persistence, vsqlite.Config{DataSource: "file:" + filepath.Join(t.TempDir(), "vault.sqlite")})
			return multiplexed.NewDriver(cp, sqlite.NewNamedDriver(cp, vsqlite.NewDBProvider()))
		},
		"memory": func(t *testing.T) multiplexed.Driver {
			t.Helper()
			cp := storagetest.MockTypeConfig(memory.Persistence, struct{}{})
			return multiplexed.NewDriver(cp, memory.NewNamedDriver(vsqlite.NewDBProvider()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDriver(t)
			ctx := t.Context()

			ch1, err := vault.NewStore(ctx, "", d, "net1", "ch1")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, ch1.Close()) })
			ch2, err := vault.NewStore(ctx, "", d, "net1", "ch2")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, ch2.Close()) })

			require.NoError(t, ch1.Store(ctx, fstore.TxWrites{TxID: "tx1", Writes: fstore.VaultWrites{"ns": {"k": {Raw: []byte("v1")}}}}))
			got, err := ch1.GetState(ctx, "ns", "k")
			require.NoError(t, err)
			require.Equal(t, []byte("v1"), got.Raw)
			other, err := ch2.GetState(ctx, "ns", "k")
			require.NoError(t, err)
			require.Nil(t, other, "ch2 has its own tables")
		})
	}
}
