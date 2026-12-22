/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	idsqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore/sqlite"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// tempDataSource returns a data source for a fresh database file under t's temp dir.
func tempDataSource(t *testing.T, name string) string {
	t.Helper()

	return fmt.Sprintf("file:%s.sqlite?_pragma=busy_timeout(1000)", path.Join(t.TempDir(), name))
}

// driverConfig returns a driver.Config whose persistence options unmarshal to c.
func driverConfig(c Config) *vmock.StorageConfig {
	cp := &vmock.StorageConfig{}
	cp.UnmarshalKeyCalls(func(_ string, v any) error {
		if ptr, ok := v.(*Config); ok {
			*ptr = c
		}
		return nil
	})

	return cp
}

// TestDriver runs the storage driver suite against stores built through NewDriver, so
// the config path, the DB provider and NewPersistence are exercised end to end.
func TestDriver(t *testing.T) {
	t.Parallel()

	ds := tempDataSource(t, "driver")
	storagetest.Run(t, func(*testing.T) driver.Driver {
		// A fresh driver per store, so each case gets its own connection: the suite closes
		// every key-value store it is given.
		return NewDriver(driverConfig(Config{DataSource: ds}))
	})
}

// TestDriverBinding runs the shared binding suites against a store built through NewDriver.
func TestDriverBinding(t *testing.T) {
	t.Parallel()

	d := NewDriver(driverConfig(Config{DataSource: tempDataSource(t, "binding")}))

	s, err := d.NewBinding(t.Context(), driver.StoreSpec{})
	require.NoError(t, err)

	store, ok := s.(*idsqlite.BindingStore)
	require.True(t, ok, "driver returns the sqlite binding store")

	sqlstoretest.TestPutBindingsMultipleEphemerals(t, store.BindingStore)
	sqlstoretest.TestManyManyPutBindings(t, store.BindingStore)
}

// TestNewNamedDriver checks the driver registers under the sqlite persistence type.
// A cancelled context fails the store constructor. The failed open is not
// kept, so the next call with a live context opens the store.
func TestNewPersistence_CancelledContext(t *testing.T) {
	t.Parallel()
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: "file:" + filepath.Join(t.TempDir(), "kvs.db")}))
	dbp := NewDBProvider()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := NewPersistence(ctx, cp, dbp, "", isqlite.NewKeyValueStore)
	require.ErrorIs(t, err, context.Canceled)

	s, err := NewPersistence(t.Context(), cp, dbp, "", isqlite.NewKeyValueStore)
	require.NoError(t, err)
	require.NoError(t, s.Close())
}

func TestNewNamedDriver(t *testing.T) {
	t.Parallel()

	nd := NewNamedDriver(driverConfig(Config{DataSource: tempDataSource(t, "named")}), NewDBProvider())

	assert.Equal(t, Persistence, nd.Name)
	assert.NotNil(t, nd.Driver)
}

// TestDriverReportsMissingDataSource checks a config without a data source is reported by
// every store constructor rather than opening a database.
func TestDriverReportsMissingDataSource(t *testing.T) {
	t.Parallel()

	d := NewDriver(driverConfig(Config{}))

	_, err := d.NewKVS(t.Context(), driver.StoreSpec{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing data source")
}

// schemaStore records how NewPersistence prepared its schema.
type schemaStore struct {
	table        string
	createSchema int
}

func (s *schemaStore) CreateSchema(context.Context) error { s.createSchema++; return nil }

// versionedSchemaStore is a schemaStore whose schema migrate.Migrate manages.
type versionedSchemaStore struct{ *schemaStore }

func (s versionedSchemaStore) StoreName() string { return s.table }
func (s versionedSchemaStore) Steps() []migrate.Step {
	return []migrate.Step{{Version: 1, Name: "create", SQL: []string{"CREATE TABLE " + s.table + " (id INT)"}}}
}

// newGenericStore is a constructor generic over DBObject, as applications such
// as Panurus write them; it must keep compiling against NewPersistence.
func newGenericStore[V sqlstore.DBObject](wrap func(*schemaStore) V) sqlstore.PersistenceConstructor[V] {
	return func(_ *sqlstore.RWDB, table sqlstore.TableName) (V, error) {
		name, err := table("kvs")
		if err != nil {
			var zero V
			return zero, err
		}
		return wrap(&schemaStore{table: name}), nil
	}
}

// TestNewPersistencePassesParams checks that the params passed to NewPersistence
// name the store's tables.
func TestNewPersistencePassesParams(t *testing.T) {
	t.Parallel()

	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: tempDataSource(t, "params")}))
	p, err := NewPersistence(t.Context(), cp, NewDBProvider(), "", newGenericStore(func(s *schemaStore) sqlstore.DBObject { return s }), "p1", "p2")
	require.NoError(t, err)
	assert.Equal(t, "fsc_p1__p2_kvs", p.(*schemaStore).table)
}

// TestNewPersistenceSchema checks how NewPersistence prepares a
// store's schema: a plain DBObject gets CreateSchema, a migrate.Versioned store
// gets its steps and a row in the versions table, and SkipCreateTable runs
// neither and refuses a Versioned store with steps pending.
func TestNewPersistenceSchema(t *testing.T) {
	t.Parallel()

	open := func(t *testing.T, c Config, wrap func(*schemaStore) sqlstore.DBObject) sqlstore.DBObject {
		t.Helper()
		p, err := NewPersistence(t.Context(), NewConfigReader(storagetest.Persistences(c)), NewDBProvider(), "", newGenericStore(wrap))
		require.NoError(t, err)
		return p
	}
	plain := func(s *schemaStore) sqlstore.DBObject { return s }
	versioned := func(s *schemaStore) sqlstore.DBObject { return versionedSchemaStore{s} }

	t.Run("plain store gets CreateSchema", func(t *testing.T) {
		t.Parallel()
		p := open(t, Config{DataSource: tempDataSource(t, "plain")}, plain)
		assert.Equal(t, 1, p.(*schemaStore).createSchema)
	})

	t.Run("SkipCreateTable skips CreateSchema", func(t *testing.T) {
		t.Parallel()
		p := open(t, Config{DataSource: tempDataSource(t, "skip"), SkipCreateTable: true}, plain)
		assert.Zero(t, p.(*schemaStore).createSchema)
	})

	t.Run("versioned store is migrated", func(t *testing.T) {
		t.Parallel()
		ds := tempDataSource(t, "versioned")
		p := open(t, Config{DataSource: ds, TablePrefix: "App"}, versioned)
		assert.Zero(t, p.(versionedSchemaStore).createSchema)

		dbs, err := NewDBProvider().Get(t.Context(), Opts{DataSource: ds})
		require.NoError(t, err)
		var version int
		require.NoError(t, dbs.ReadDB.QueryRow("SELECT version FROM app_schema_versions WHERE store = 'app_kvs'").Scan(&version))
		assert.Equal(t, 1, version)
	})

	t.Run("SkipCreateTable refuses a pending store", func(t *testing.T) {
		t.Parallel()
		ds := tempDataSource(t, "versionedskip")
		_, err := NewPersistence(t.Context(), NewConfigReader(storagetest.Persistences(Config{DataSource: ds, SkipCreateTable: true})), NewDBProvider(), "", newGenericStore(versioned))
		require.ErrorIs(t, err, migrate.ErrPending)

		dbs, err := NewDBProvider().Get(t.Context(), Opts{DataSource: ds})
		require.NoError(t, err)
		var n int
		require.NoError(t, dbs.ReadDB.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE '%schema_versions'").Scan(&n))
		assert.Zero(t, n)
	})
}
