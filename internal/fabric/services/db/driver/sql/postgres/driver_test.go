/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/mock"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
)

// errFake stands in for any failure the driver only passes through. It is a
// sentinel so the assertions can match it with errors.Is rather than on text.
var errFake = errors.New("fake failure")

// fakeDbProvider hands out a pre-built RWDB instead of dialling a server, so the
// driver surface is exercised without a database. A nil err yields dbs.
type fakeDbProvider struct {
	dbs  *drivercommon.RWDB
	err  error
	opts []postgres.Opts
}

func (p *fakeDbProvider) Get(_ context.Context, o postgres.Opts) (*drivercommon.RWDB, error) {
	p.opts = append(p.opts, o)
	if p.err != nil {
		return nil, p.err
	}
	return p.dbs, nil
}

// mockDB returns an RWDB whose read and write handles are the same sqlmock
// connection, matching Open's single-handle layout, plus the mock controller.
// Every store is recorded at version 1 in the versions table, so opening one
// reads its row and runs no schema step: these tests assert on construction,
// not on DDL.
func mockDB(t *testing.T, checkOnly bool, steps int) (*drivercommon.RWDB, sqlmock.Sqlmock) {
	t.Helper()
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	expectMigrated(m, checkOnly, steps)
	return &drivercommon.RWDB{ReadDB: db, WriteDB: db}, m
}

// expectMigrated expects the read of a store's row in the versions table,
// answers that the store is at version steps with readable_by steps, so that no
// step is pending, not even a required contract step, and expects the opener to
// be recorded and the row to be read again in one transaction; without checkOnly
// it first answers that the openers table exists.
func expectMigrated(m sqlmock.Sqlmock, checkOnly bool, steps int) {
	row := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"version", "readable_by"}).AddRow(steps, steps)
	}
	m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	m.ExpectQuery("SELECT version, readable_by FROM").WillReturnRows(row())
	if !checkOnly {
		m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	}
	m.ExpectBegin()
	m.ExpectExec("INSERT INTO fsc_schema_openers").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("SELECT version, readable_by FROM").WillReturnRows(row())
	m.ExpectCommit()
}

// validConfig builds a Config the driver accepts: GetOpts only requires a
// non-empty data source, and no connection is made to it.
func validConfig() dbdriver.Config {
	cp := &mock.ConfigProvider{}
	cp.UnmarshalKeyCalls(func(_ string, val any) error {
		o, ok := val.(*postgres.Config)
		if !ok {
			return nil
		}
		o.DataSource = "postgres://user:pass@localhost:5432/testdb"
		return nil
	})
	return cp
}

// emptyConfig leaves the data source empty, which GetOpts rejects. It is the
// cheapest way to reach every constructor's config-failure branch.
func emptyConfig() dbdriver.Config {
	return &mock.ConfigProvider{}
}

func TestNewNamedDriver(t *testing.T) {
	t.Parallel()

	nd := NewNamedDriver(validConfig(), &fakeDbProvider{})
	require.Equal(t, Persistence, nd.Name)
	require.Equal(t, driver.PersistenceType("postgres"), nd.Name)
	require.NotNil(t, nd.Driver)
}

func TestNewDriverWithDbProvider(t *testing.T) {
	t.Parallel()

	p := &fakeDbProvider{}
	d := NewDriverWithDbProvider(validConfig(), p)
	require.NotNil(t, d.cp)
	require.Same(t, p, d.dbProvider)
}

// The four store constructors share NewPersistenceWithOpts, so they are covered
// as a table over the Driver methods rather than one test each.
func TestDriverStoreConstructors(t *testing.T) {
	t.Parallel()

	// steps is the number of schema steps of each store.
	for name, tc := range map[string]struct {
		steps    int
		newStore func(*Driver) (any, error)
	}{
		"EndorseTx": {3, func(d *Driver) (any, error) { return d.NewEndorseTx(t.Context(), "") }},
		"Metadata":  {1, func(d *Driver) (any, error) { return d.NewMetadata(t.Context(), "") }},
		"Envelope":  {1, func(d *Driver) (any, error) { return d.NewEnvelope(t.Context(), "") }},
		"Vault":     {2, func(d *Driver) (any, error) { return d.NewVault(t.Context(), "") }},
	} {
		t.Run(name+"/valid", func(t *testing.T) {
			t.Parallel()
			dbs, _ := mockDB(t, false, tc.steps)
			s, err := tc.newStore(NewDriverWithDbProvider(validConfig(), &fakeDbProvider{dbs: dbs}))
			require.NoError(t, err)
			require.NotNil(t, s)
		})

		t.Run(name+"/invalid config", func(t *testing.T) {
			t.Parallel()
			dbs, _ := mockDB(t, false, tc.steps)
			_, err := tc.newStore(NewDriverWithDbProvider(emptyConfig(), &fakeDbProvider{dbs: dbs}))
			require.ErrorContains(t, err, "missing data source")
		})

		t.Run(name+"/db open failure", func(t *testing.T) {
			t.Parallel()
			p := &fakeDbProvider{err: errFake}
			_, err := tc.newStore(NewDriverWithDbProvider(validConfig(), p))
			require.ErrorContains(t, err, "error opening db")
			require.ErrorIs(t, err, errFake)
		})
	}
}

// The params passed to a Driver method become the table-name parameters, and
// reach the provider as Opts.TableNameParams.
func TestNewPersistenceWithOptsPassesParams(t *testing.T) {
	t.Parallel()

	dbs, _ := mockDB(t, false, 3)
	p := &fakeDbProvider{dbs: dbs}
	d := NewDriverWithDbProvider(validConfig(), p)

	_, err := d.NewEndorseTx(t.Context(), "", "chan", "ns")
	require.NoError(t, err)
	require.Len(t, p.opts, 1)
	require.Equal(t, []string{"chan", "ns"}, p.opts[0].TableNameParams)
	require.Equal(t, "postgres://user:pass@localhost:5432/testdb", p.opts[0].DataSource)
}

// SkipCreateTable runs no schema step: opening a store that is up to date only
// reads its row in the versions table and records the opener, and a store with a step pending fails
// with migrate.ErrPending. The mock fails any statement it does not expect, and
// ExpectationsWereMet confirms that nothing else ran.
func TestNewPersistenceWithOptsSkipCreateTable(t *testing.T) {
	t.Parallel()

	cp := &mock.ConfigProvider{}
	cp.UnmarshalKeyCalls(func(_ string, val any) error {
		o, ok := val.(*postgres.Config)
		if !ok {
			return nil
		}
		o.DataSource = "postgres://localhost:5432/testdb"
		o.SkipCreateTable = true
		return nil
	})

	t.Run("up to date", func(t *testing.T) {
		t.Parallel()
		dbs, m := mockDB(t, true, 2)
		store, err := NewDriverWithDbProvider(cp, &fakeDbProvider{dbs: dbs}).NewVault(t.Context(), "")
		require.NoError(t, err)
		require.NotNil(t, store)
		require.NoError(t, m.ExpectationsWereMet())
	})

	t.Run("pending", func(t *testing.T) {
		t.Parallel()
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		// The vault has a contract step, so Migrate checks whether its table exists.
		m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		_, err = NewDriverWithDbProvider(cp, &fakeDbProvider{dbs: &drivercommon.RWDB{ReadDB: db, WriteDB: db}}).NewVault(t.Context(), "")
		require.ErrorIs(t, err, migrate.ErrPending)
		require.NoError(t, m.ExpectationsWereMet())
	})
}

func TestNewPersistenceWithOptsBadTablePrefix(t *testing.T) {
	t.Parallel()

	cp := &mock.ConfigProvider{}
	cp.UnmarshalKeyCalls(func(_ string, val any) error {
		o, ok := val.(*postgres.Config)
		if !ok {
			return nil
		}
		o.DataSource = "postgres://localhost:5432/testdb"
		// Only letters and underscores are legal in a table prefix.
		o.TablePrefix = "bad-prefix"
		return nil
	})

	dbs, _ := mockDB(t, false, 2)
	d := NewDriverWithDbProvider(cp, &fakeDbProvider{dbs: dbs})

	_, err := d.NewEndorseTx(t.Context(), "")
	require.ErrorContains(t, err, "illegal character in table prefix")
}

// A constructor error propagates unwrapped, and stops CreateSchema from running.
func TestNewPersistenceWithOptsConstructorError(t *testing.T) {
	t.Parallel()

	dbs, _ := mockDB(t, false, 2)
	d := NewDriverWithDbProvider(validConfig(), &fakeDbProvider{dbs: dbs})

	_, err := postgres.NewPersistenceWithOpts(t.Context(), d.cp, d.dbProvider, "",
		func(*drivercommon.RWDB, sqlcommon.TableName) (*VaultStore, error) { return nil, errFake })
	require.ErrorIs(t, err, errFake)
}

// The build* helpers ask the TableName for their own table. The chosen
// table is held in an unexported field, so each store is asserted through the
// query it issues, which is the only place the choice is observable — and the
// only thing that would catch a store wired to a sibling's table.
func TestBuildStores(t *testing.T) {
	t.Parallel()

	table, err := sqlcommon.NewTableName("test", "chan")
	require.NoError(t, err)

	// Every store here reads through SimpleKeyDataStore, so one read is enough
	// to reveal which table it was given.
	for name, read := range map[string]struct {
		table string
		get   func(*drivercommon.RWDB) error
	}{
		"EndorseTx": {"test_chan_etx", func(dbs *drivercommon.RWDB) error {
			s, err := NewEndorseTxStore(dbs, table)
			require.NoError(t, err)
			_, err = s.GetEndorseTx(context.Background(), "k")
			return err
		}},
		"Envelope": {"test_chan_env", func(dbs *drivercommon.RWDB) error {
			s, err := NewEnvelopeStore(dbs, table)
			require.NoError(t, err)
			_, err = s.GetEnvelope(context.Background(), "k")
			return err
		}},
		"Metadata": {"test_chan_meta", func(dbs *drivercommon.RWDB) error {
			s, err := NewMetadataStore(dbs, table)
			require.NoError(t, err)
			_, err = s.GetMetadata(context.Background(), "k")
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db, m, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })

			m.ExpectQuery("SELECT data FROM " + read.table + " WHERE key = $1").
				WithArgs("k").
				WillReturnRows(sqlmock.NewRows([]string{"data"}).AddRow([]byte("v")))

			require.NoError(t, read.get(&drivercommon.RWDB{ReadDB: db, WriteDB: db}))
			// The exact-match expectation above only fails the read; this is
			// what fails the test if the store queried a different table.
			require.NoError(t, m.ExpectationsWereMet())
		})
	}

	// The vault store keeps its two tables in an exported-to-the-package field,
	// so it is checked directly.
	t.Run("Vault", func(t *testing.T) {
		t.Parallel()
		dbs, _ := mockDB(t, false, 2)
		s, err := NewVaultStore(dbs, table)
		require.NoError(t, err)
		require.NotNil(t, s.VaultStore)
		require.Equal(t, "test_chan_vstate", s.tables.StateTable)
		require.Equal(t, "test_chan_vstatus", s.tables.StatusTable)
		require.Same(t, dbs.WriteDB, s.writeDB)
	})
}

// TestBuildStoresUseReadAndWriteDBs pins which pool each store talks to.
// TestBuildStores passes one mock as both ReadDB and WriteDB, so it cannot see
// the two being swapped; these subtests give the store two distinct mocks and
// fail if a read lands on the write pool or a write on the read pool.
func TestBuildStoresUseReadAndWriteDBs(t *testing.T) {
	t.Parallel()

	table, err := sqlcommon.NewTableName("test", "chan")
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		table string
		get   func(*drivercommon.RWDB) error
		put   func(*drivercommon.RWDB) error
	}{
		"EndorseTx": {"test_chan_etx", func(dbs *drivercommon.RWDB) error {
			s, err := NewEndorseTxStore(dbs, table)
			if err != nil {
				return err
			}
			_, err = s.GetEndorseTx(context.Background(), "k")
			return err
		}, func(dbs *drivercommon.RWDB) error {
			s, err := NewEndorseTxStore(dbs, table)
			if err != nil {
				return err
			}
			return s.PutEndorseTx(context.Background(), "k", []byte("v"))
		}},
		"Envelope": {"test_chan_env", func(dbs *drivercommon.RWDB) error {
			s, err := NewEnvelopeStore(dbs, table)
			if err != nil {
				return err
			}
			_, err = s.GetEnvelope(context.Background(), "k")
			return err
		}, func(dbs *drivercommon.RWDB) error {
			s, err := NewEnvelopeStore(dbs, table)
			if err != nil {
				return err
			}
			return s.PutEnvelope(context.Background(), "k", []byte("v"))
		}},
		"Metadata": {"test_chan_meta", func(dbs *drivercommon.RWDB) error {
			s, err := NewMetadataStore(dbs, table)
			if err != nil {
				return err
			}
			_, err = s.GetMetadata(context.Background(), "k")
			return err
		}, func(dbs *drivercommon.RWDB) error {
			s, err := NewMetadataStore(dbs, table)
			if err != nil {
				return err
			}
			return s.PutMetadata(context.Background(), "k", []byte("v"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			readDB, readMock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = readDB.Close() })

			writeDB, writeMock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = writeDB.Close() })

			dbs := &drivercommon.RWDB{ReadDB: readDB, WriteDB: writeDB}

			// A read must go to the read pool. An unexpected call on either mock
			// fails the call itself, so a read sent to writeMock errors here.
			readMock.ExpectQuery("SELECT data FROM " + tc.table).
				WithArgs("k").
				WillReturnRows(sqlmock.NewRows([]string{"data"}).AddRow([]byte("v")))
			require.NoError(t, tc.get(dbs))
			require.NoError(t, readMock.ExpectationsWereMet())
			require.NoError(t, writeMock.ExpectationsWereMet())

			// And a write must go to the write pool.
			writeMock.ExpectExec("INSERT INTO " + tc.table).
				WillReturnResult(sqlmock.NewResult(1, 1))
			require.NoError(t, tc.put(dbs))
			require.NoError(t, writeMock.ExpectationsWereMet())
			require.NoError(t, readMock.ExpectationsWereMet())
		})
	}
}
