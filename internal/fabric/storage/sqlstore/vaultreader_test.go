/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore_test

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"io"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var errIsoMap = errors.New("unsupported isolation level")

// failingIsoMapper rejects every isolation level, so buildTxLockVaultReader
// fails before it reaches BeginTx.
type failingIsoMapper struct{}

func (failingIsoMapper) Map(vstore.IsolationLevel) (sql.IsolationLevel, error) {
	return sql.LevelDefault, errIsoMap
}

func newVaultMockWithIso(t *testing.T, il isqlstore.IsolationLevelMapper) (*sqlstore.VaultStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mockDB, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	return sqlstore.NewVaultStore(db, db, vaultTables, passthroughWrapper{}, idKey, il, 0, sqlbuild.Dollar), mockDB
}

// defaultIsoMapper maps every isolation level to the default one.
type defaultIsoMapper struct{}

func (defaultIsoMapper) Map(vstore.IsolationLevel) (sql.IsolationLevel, error) {
	return sql.LevelDefault, nil
}

// newVaultMockT is the testify equivalent of the package's newVaultMock, which
// asserts through Gomega and so cannot be called from these tests.
func newVaultMockT(t *testing.T) (*sqlstore.VaultStore, sqlmock.Sqlmock) {
	t.Helper()
	return newVaultMockWithIso(t, defaultIsoMapper{})
}

// expectTxLock sets up the status-table insert NewTxLockVaultReader always runs.
func expectTxLock(mockDB sqlmock.Sqlmock, txID string) {
	mockDB.
		ExpectExec("INSERT INTO status (tx_id,code) VALUES ($1,$2) ON CONFLICT DO NOTHING").
		WithArgs(txID, int64(fstore.TxStatusBusy)).
		WillReturnResult(sqlmock.NewResult(1, 1))
}

// readerCalls exercises one VaultReader method each, discarding the values so
// the tests below only have to care about the error.
var readerCalls = map[string]func(r fstore.LockedVaultReader) error{
	"GetState": func(r fstore.LockedVaultReader) error {
		_, err := r.GetState(context.Background(), "ns", "k")
		return err
	},
	"GetStates": func(r fstore.LockedVaultReader) error {
		_, err := r.GetStates(context.Background(), "ns", "k")
		return err
	},
	"GetStateRange": func(r fstore.LockedVaultReader) error {
		_, err := r.GetStateRange(context.Background(), "ns", vstore.KeyRange{Start: "a", End: "z"})
		return err
	},
	"GetAllStates": func(r fstore.LockedVaultReader) error {
		_, err := r.GetAllStates(context.Background(), "ns")
		return err
	},
	"GetStateMetadata": func(r fstore.LockedVaultReader) error {
		_, _, err := r.GetStateMetadata(context.Background(), "ns", "k")
		return err
	},
	"GetLast": func(r fstore.LockedVaultReader) error {
		_, err := r.GetLast(context.Background())
		return err
	},
	"GetTxStatus": func(r fstore.LockedVaultReader) error {
		_, err := r.GetTxStatus(context.Background(), "tx1")
		return err
	},
	"GetTxStatuses": func(r fstore.LockedVaultReader) error {
		_, err := r.GetTxStatuses(context.Background(), "tx1")
		return err
	},
	"GetAllTxStatuses": func(r fstore.LockedVaultReader) error {
		_, err := r.GetAllTxStatuses(context.Background(), vstore.NewNoPagination())
		return err
	},
}

// Every txVaultReader method opens the underlying reader lazily on first use.
// When that open fails, the failure must surface from the method itself — and
// keep surfacing, since once.Do will not retry the open. Done must still be
// safe to call afterwards.
func TestTxVaultReader_LazyOpenFailurePropagates(t *testing.T) {
	t.Parallel()
	for name, call := range readerCalls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, mockDB := newVaultMockWithIso(t, failingIsoMapper{})
			expectTxLock(mockDB, "tx1")

			reader, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
			require.NoError(t, err)

			require.ErrorIs(t, call(reader), errIsoMap)
			require.ErrorIs(t, call(reader), errIsoMap, "the cached open failure must be reported again")
			require.NoError(t, reader.Done())
			require.NoError(t, mockDB.ExpectationsWereMet())
		})
	}
}

// The reader is opened once and reused: a second call must not begin a second
// transaction.
func TestTxVaultReader_OpensOnce(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	expectTxLock(mockDB, "tx1")
	mockDB.ExpectBegin()
	mockDB.
		ExpectQuery("SELECT tx_id, code, message FROM status WHERE tx_id = $1").
		WithArgs("tx1").
		WillReturnRows(sqlmock.NewRows([]string{"tx_id", "code", "message"}).
			AddRow("tx1", int64(fstore.TxStatusValid), "ok"))
	mockDB.
		ExpectQuery("SELECT tx_id, code, message FROM status WHERE tx_id = $1").
		WithArgs("tx2").
		WillReturnRows(sqlmock.NewRows([]string{"tx_id", "code", "message"}))
	mockDB.ExpectCommit()

	reader, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
	require.NoError(t, err)

	status, err := reader.GetTxStatus(context.Background(), "tx1")
	require.NoError(t, err)
	require.Equal(t, "tx1", status.TxID)

	_, err = reader.GetTxStatus(context.Background(), "tx2")
	require.NoError(t, err)

	require.NoError(t, reader.Done())
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// The other side of LazyOpenFailurePropagates: once the reader opens, each
// method must delegate to the underlying vaultReader rather than stop at the
// open. Each case runs against its own reader so the expectations stay
// independent of the order the methods are exercised in.
func TestTxVaultReader_DelegatesAfterOpen(t *testing.T) {
	t.Parallel()
	stateCols := []string{"pkey", "kversion", "val"}
	statusCols := []string{"tx_id", "code", "message"}

	for _, tc := range []struct {
		name  string
		query string
		args  []sqldriver.Value
		cols  []string
		run   func(r fstore.LockedVaultReader) error
	}{
		{
			name:  "GetState",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2))",
			args:  []sqldriver.Value{"ns", "k1"},
			cols:  stateCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetState(context.Background(), "ns", "k1")
				return err
			},
		},
		{
			name:  "GetStates",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2,$3))",
			args:  []sqldriver.Value{"ns", "k1", "k2"},
			cols:  stateCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetStates(context.Background(), "ns", "k1", "k2")
				return err
			},
		},
		{
			name:  "GetStateRange",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND (pkey >= $2 AND pkey < $3)) ORDER BY pkey ASC",
			args:  []sqldriver.Value{"ns", "a", "z"},
			cols:  stateCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetStateRange(context.Background(), "ns", vstore.KeyRange{Start: "a", End: "z"})
				return err
			},
		},
		{
			name:  "GetAllStates",
			query: "SELECT pkey, kversion, val FROM state WHERE ns = $1",
			args:  []sqldriver.Value{"ns"},
			cols:  stateCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetAllStates(context.Background(), "ns")
				return err
			},
		},
		{
			name:  "GetStateMetadata",
			query: "SELECT metadata, kversion FROM state WHERE (ns = $1 AND pkey = $2)",
			args:  []sqldriver.Value{"ns", "k1"},
			cols:  []string{"metadata", "kversion"},
			run: func(r fstore.LockedVaultReader) error {
				_, _, err := r.GetStateMetadata(context.Background(), "ns", "k1")
				return err
			},
		},
		{
			name:  "GetTxStatus",
			query: "SELECT tx_id, code, message FROM status WHERE tx_id = $1",
			args:  []sqldriver.Value{"tx1"},
			cols:  statusCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetTxStatus(context.Background(), "tx1")
				return err
			},
		},
		{
			name:  "GetTxStatuses",
			query: "SELECT tx_id, code, message FROM status WHERE tx_id IN ($1)",
			args:  []sqldriver.Value{"tx1"},
			cols:  statusCols,
			run: func(r fstore.LockedVaultReader) error {
				_, err := r.GetTxStatuses(context.Background(), "tx1")
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, mockDB := newVaultMockT(t)
			expectTxLock(mockDB, "tx1")
			mockDB.ExpectBegin()
			mockDB.ExpectQuery(tc.query).WithArgs(tc.args...).
				WillReturnRows(sqlmock.NewRows(tc.cols))
			mockDB.ExpectCommit()

			reader, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
			require.NoError(t, err)

			require.NoError(t, tc.run(reader))
			require.NoError(t, reader.Done())
			require.NoError(t, mockDB.ExpectationsWereMet())
		})
	}
}

func TestTxVaultReader_BeginFails(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	expectTxLock(mockDB, "tx1")
	beginErr := errors.New("cannot begin")
	mockDB.ExpectBegin().WillReturnError(beginErr)

	reader, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
	require.NoError(t, err)

	_, err = reader.GetLast(context.Background())
	require.ErrorIs(t, err, beginErr)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// Done on an unopened reader is a no-op: newTxVaultReader installs a release
// that does nothing until the real one replaces it.
func TestTxVaultReader_DoneWithoutOpening(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	expectTxLock(mockDB, "tx1")

	reader, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
	require.NoError(t, err)
	require.NoError(t, reader.Done())
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// The global-lock reader takes the store's write lock on open and releases it
// on Done, so a second reader can only open after the first is done.
func TestGlobalLockVaultReader_HoldsAndReleasesLock(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	mockDB.
		ExpectQuery("SELECT tx_id, code, message FROM status WHERE tx_id = $1").
		WithArgs("tx1").
		WillReturnRows(sqlmock.NewRows([]string{"tx_id", "code", "message"}))

	reader, err := store.NewGlobalLockVaultReader(context.Background())
	require.NoError(t, err)

	_, err = reader.GetTxStatus(context.Background(), "tx1")
	require.NoError(t, err)

	require.False(t, store.GlobalLock.TryLock(), "lock must be held while the reader is open")
	require.NoError(t, reader.Done())
	require.True(t, store.GlobalLock.TryLock(), "lock must be free after Done")
	store.GlobalLock.Unlock()

	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestVaultStore_Close(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	mockDB.ExpectClose()

	require.NoError(t, store.Close())
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestCreateSchema(t *testing.T) {
	t.Parallel()

	for name, create := range map[string]func(db *sql.DB) error{
		"envelope":  func(db *sql.DB) error { return mockEnvelopeStore(db).CreateSchema(t.Context()) },
		"endorsetx": func(db *sql.DB) error { return mockEndorseTXStore(db).CreateSchema(t.Context()) },
		"metadata":  func(db *sql.DB) error { return mockMetadataStore(db).CreateSchema(t.Context()) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, mockDB, err := sqlmock.New()
			require.NoError(t, err)

			// CreateSchema runs its DDL inside a transaction.
			mockDB.ExpectBegin()
			mockDB.ExpectExec(".*").WillReturnResult(sqlmock.NewResult(0, 0))
			mockDB.ExpectCommit()

			require.NoError(t, create(db))
			require.NoError(t, mockDB.ExpectationsWereMet())
		})
	}
}

// A write with no Raw bytes is a delete: the version is cleared so the row
// records the absence rather than a stale version, and the metadata goes with
// the value.
func TestUpsertStates_Delete(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	statements, err := store.UpsertStatements(fstore.VaultWrites{
		"ns": {"k1": driver.VaultValue{Raw: nil, Version: []byte("1")}},
	}, fstore.VaultMetaWrites{})
	require.NoError(t, err)
	require.Len(t, statements, 1)
	require.True(t, strings.HasSuffix(statements[0].Query, "metadata = EXCLUDED.metadata"), statements[0].Query)
	require.Contains(t, statements[0].Query, "val = EXCLUDED.val")
	require.Equal(t, []any{"ns", "k1", []byte(nil), driver.RawVersion(nil), []byte{}}, statements[0].Params)
}

// A delete clears the metadata even when the transaction also writes it, as
// Fabric commits a delete.
func TestUpsertStates_DeleteWithMetadata(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	statements, err := store.UpsertStatements(fstore.VaultWrites{
		"ns": {"k1": driver.VaultValue{Raw: nil, Version: []byte("1")}},
	}, fstore.VaultMetaWrites{
		"ns": {"k1": fstore.VaultMetadataValue{Metadata: map[string][]byte{"m": []byte("v")}, Version: []byte("1")}},
	})
	require.NoError(t, err)
	require.Len(t, statements, 1)
	require.Equal(t, []any{"ns", "k1", []byte(nil), driver.RawVersion(nil), []byte{}}, statements[0].Params)
}

// A metadata write with no matching value write still produces a row, via the
// second loop over metaWrites, and keeps the stored value on a conflict.
func TestUpsertStates_MetaOnly(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	statements, err := store.UpsertStatements(fstore.VaultWrites{}, fstore.VaultMetaWrites{
		"ns": {"k1": fstore.VaultMetadataValue{
			Metadata: map[string][]byte{"m": []byte("v")},
			Version:  []byte("1"),
		}},
	})
	require.NoError(t, err)
	require.Len(t, statements, 1)
	query, args := statements[0].Query, statements[0].Params
	require.Contains(t, query, "INSERT INTO state")
	require.True(t, strings.HasSuffix(query, "DO UPDATE SET kversion = EXCLUDED.kversion, metadata = EXCLUDED.metadata"), query)
	require.Len(t, args, 5)
	require.Equal(t, "ns", args[0])
	require.Equal(t, "k1", args[1])
	// No value write for this key, so the row carries empty value bytes, the
	// version from the metadata write, and the encoded metadata. The encoding
	// itself is covered by the round-trip test in vault_test.go.
	require.Equal(t, []byte{}, args[2])
	require.Equal(t, driver.RawVersion("1"), args[3])
	require.NotEmpty(t, args[4])
}

// A value and its metadata carrying different versions is suspicious but not
// fatal: the row is still written.
func TestUpsertStates_VersionMismatch(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	statements, err := store.UpsertStatements(fstore.VaultWrites{
		"ns": {"k1": driver.VaultValue{Raw: []byte("v"), Version: []byte("1")}},
	}, fstore.VaultMetaWrites{
		"ns": {"k1": fstore.VaultMetadataValue{
			Metadata: map[string][]byte{"m": []byte("v")},
			Version:  []byte("2"),
		}},
	})
	require.NoError(t, err)
	require.Len(t, statements, 1)
	require.Len(t, statements[0].Params, 5)
}

func TestUpsertStates_NoValues(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	statements, err := store.UpsertStatements(fstore.VaultWrites{}, fstore.VaultMetaWrites{})
	require.NoError(t, err)
	require.Empty(t, statements)
}

// A key with no row is not an error: the vault reports absent metadata as nil.
func TestGetStateMetadata_NoRows(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	mockDB.
		ExpectQuery("SELECT metadata, kversion FROM state WHERE (ns = $1 AND pkey = $2)").
		WithArgs("ns", "k1").
		WillReturnRows(sqlmock.NewRows([]string{"metadata", "kversion"}))

	meta, version, err := store.GetStateMetadata(context.Background(), "ns", "k1")
	require.NoError(t, err)
	require.Nil(t, meta)
	require.Nil(t, version)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestGetStateMetadata_QueryFails(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	queryErr := errors.New("query failed")
	mockDB.
		ExpectQuery("SELECT metadata, kversion FROM state WHERE (ns = $1 AND pkey = $2)").
		WithArgs("ns", "k1").
		WillReturnError(queryErr)

	_, _, err := store.GetStateMetadata(context.Background(), "ns", "k1")
	require.ErrorIs(t, err, queryErr)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// Metadata that isn't valid gob surfaces as a decode error rather than a panic.
func TestGetStateMetadata_BadMetadata(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	mockDB.
		ExpectQuery("SELECT metadata, kversion FROM state WHERE (ns = $1 AND pkey = $2)").
		WithArgs("ns", "k1").
		WillReturnRows(sqlmock.NewRows([]string{"metadata", "kversion"}).
			AddRow([]byte{0xff, 0x00, 0x42}, []byte("1")))

	_, _, err := store.GetStateMetadata(context.Background(), "ns", "k1")
	require.Error(t, err)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestQueryState_QueryFails(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	queryErr := errors.New("query failed")
	mockDB.
		ExpectQuery("SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2))").
		WithArgs("ns", "k1").
		WillReturnError(queryErr)

	_, err := store.GetStates(context.Background(), "ns", "k1")
	require.ErrorIs(t, err, queryErr)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// No transaction IDs means no query: the reader short-circuits to an empty
// iterator rather than building a WHERE with an empty IN list.
func TestGetTxStatuses_NoIDs(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)

	it, err := store.GetTxStatuses(context.Background())
	require.NoError(t, err)
	require.NotNil(t, it)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestGetAllTxStatuses_NilPagination(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMockT(t)

	_, err := store.GetAllTxStatuses(context.Background(), nil)
	require.Error(t, err)
}

// GetState surfaces a failure from the underlying GetStates query rather than
// returning a zero read.
func TestGetState_QueryFails(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMockT(t)
	queryErr := errors.New("query failed")
	mockDB.
		ExpectQuery("SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2))").
		WithArgs("ns", "k1").
		WillReturnError(queryErr)

	_, err := store.GetState(context.Background(), "ns", "k1")
	require.ErrorIs(t, err, queryErr)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// A connection lost while reading rows reaches the caller through the store's
// SQLErrorWrapper, so the committer sees driver.ErrConnectionLost and retries
// the block instead of degrading it.
func TestVaultReads_RowErrorIsWrapped(t *testing.T) {
	t.Parallel()

	reads := map[string]func(s *sqlstore.VaultStore) error{
		"GetTxStatus": func(s *sqlstore.VaultStore) error {
			_, err := s.GetTxStatus(context.Background(), "tx")
			return err
		},
		"GetLast": func(s *sqlstore.VaultStore) error {
			_, err := s.GetLast(context.Background())
			return err
		},
		"GetTxStatuses": func(s *sqlstore.VaultStore) error {
			it, err := s.GetTxStatuses(context.Background(), "tx")
			if err != nil {
				return err
			}
			_, err = iterators.ReadAllPointers(it)
			return err
		},
		"GetStates": func(s *sqlstore.VaultStore) error {
			it, err := s.GetStates(context.Background(), "ns", "k")
			if err != nil {
				return err
			}
			_, err = iterators.ReadAllPointers(it)
			return err
		},
		"GetStateRange": func(s *sqlstore.VaultStore) error {
			it, err := s.GetStateRange(context.Background(), "ns", vstore.KeyRange{Start: "a", End: "z"})
			if err != nil {
				return err
			}
			_, err = iterators.ReadAllPointers(it)
			return err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db, mockDB, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			store := sqlstore.NewVaultStore(db, db, vaultTables, &postgres.ErrorMapper{}, idKey, defaultIsoMapper{}, 0, sqlbuild.Dollar)
			mockDB.ExpectQuery("SELECT").WillReturnRows(
				sqlmock.NewRows([]string{"a", "b", "c"}).AddRow("x", "y", "z").RowError(0, io.ErrUnexpectedEOF))

			err = read(store)
			require.ErrorContains(t, err, io.ErrUnexpectedEOF.Error())
			require.ErrorIs(t, err, vstore.ErrConnectionLost)
		})
	}
}
