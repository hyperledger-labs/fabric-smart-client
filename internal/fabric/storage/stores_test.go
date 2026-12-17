/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	fpostgres "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/postgres"
	fsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

func TestMain(m *testing.M) { os.Exit(postgrestest.RunTests(m)) }

// TestStoreWriteRules opens the envelope, endorse-tx and metadata stores through the
// multiplexed driver, as a node does, on the memory and SQLite drivers, and checks that each
// follows its write rule in a table of its own. The driver's three store types are one
// interface, so the compiler does not catch a driver method or a constructor here that opens
// another store.
func TestStoreWriteRules(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(*testing.T) (vstore.Config, multiplexed.Driver, []string){
		// The memory driver keeps every table of the process in one in-memory database, which
		// the other tests of this package open too, so the stores get tables of their own.
		"memory": func(*testing.T) (vstore.Config, multiplexed.Driver, []string) {
			cp := storagetest.MockTypeConfig(memory.Persistence, struct{}{})
			return cp, multiplexed.NewDriver(cp, memory.NewNamedDriver(sqlite.NewDBProvider())), []string{rand.Text()}
		},
		"sqlite": func(t *testing.T) (vstore.Config, multiplexed.Driver, []string) {
			t.Helper()
			cp := storagetest.MockTypeConfig(fsqlite.Persistence, sqlite.Config{DataSource: "file:" + filepath.Join(t.TempDir(), "stores.sqlite")})
			return cp, multiplexed.NewDriver(cp, fsqlite.NewNamedDriver(cp, sqlite.NewDBProvider())), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cp, d, params := open(t)
			checkWriteRules(t, cp, d, params...)
		})
	}
}

// TestStoreWriteRulesPostgres runs the checks of [TestStoreWriteRules] on the Postgres driver.
func TestStoreWriteRulesPostgres(t *testing.T) {
	t.Parallel()
	cp := storagetest.MockTypeConfig(fpostgres.Persistence, postgres.Config{DataSource: postgrestest.NewTestDB(t)})
	checkWriteRules(t, cp, multiplexed.NewDriver(cp, fpostgres.NewNamedDriver(cp, postgres.NewDBProvider())))
}

// writeRuleStore is one store under test, reduced to a put and a get of bytes under key.
type writeRuleStore struct {
	put       func(ctx context.Context, key Key, data []byte) error
	get       func(ctx context.Context, key Key) ([]byte, error)
	writeOnce bool
}

// checkWriteRules opens each store through d and checks that a second put of the same
// bytes returns nil, and that a put of different bytes keeps the first value and fails with
// [vstore.ErrConflict] on a write-once store and returns nil on the first-wins metadata store.
// The stores write different bytes under one key, so two stores opened on one table fail it.
// params name the stores' tables, as they do for [NewEnvelopeStore].
func checkWriteRules(t *testing.T, cp vstore.Config, d multiplexed.Driver, params ...string) {
	t.Helper()
	ctx := t.Context()

	env, err := NewEnvelopeStore(ctx, cp, d, params...)
	require.NoError(t, err)
	etx, err := NewEndorseTxStore(ctx, cp, d, params...)
	require.NoError(t, err)
	meta, err := NewMetadataStore(ctx, cp, d, params...)
	require.NoError(t, err)

	for name, s := range map[string]writeRuleStore{
		"envelope":  {put: env.PutEnvelope, get: env.GetEnvelope, writeOnce: true},
		"endorsetx": {put: etx.PutEndorseTx, get: etx.GetEndorseTx, writeOnce: true},
		"metadata": {
			put: func(ctx context.Context, key Key, data []byte) error {
				return meta.PutMetadata(ctx, key, driver.TransientMap{"k": data})
			},
			get: func(ctx context.Context, key Key) ([]byte, error) {
				m, err := meta.GetMetadata(ctx, key)
				return m["k"], err
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			key := Key{Network: "net", Channel: "ch", TxID: "tx"}
			first := []byte(name + "-first")
			require.NoError(t, s.put(ctx, key, first))
			require.NoError(t, s.put(ctx, key, first))
			err := s.put(ctx, key, []byte(name+"-second"))
			if s.writeOnce {
				require.ErrorIs(t, err, vstore.ErrConflict)
			} else {
				require.NoError(t, err)
			}
			got, err := s.get(ctx, key)
			require.NoError(t, err)
			require.Equal(t, first, got)
		})
	}
}
