/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore_test

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// idKey binds keys unchanged, so the asserted args are the raw values.
func idKey(k vstore.PKey) any { return k }

// isoMapper maps every isolation level to the default one. Only
// NewTxLockVaultReader's lazy reader would use it, and these tests never
// force that reader open.
type isoMapper struct{}

func (isoMapper) Map(vstore.IsolationLevel) (sql.IsolationLevel, error) {
	return sql.LevelDefault, nil
}

// wrapError passes errors through unchanged.
type passthroughWrapper struct{}

func (passthroughWrapper) WrapError(err error) error { return err }

var vaultTables = sqlstore.VaultTables{StateTable: "state", StatusTable: "status"}

func newVaultMock(t *testing.T) (*sqlstore.VaultStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mockDB, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	store := sqlstore.NewVaultStore(db, db, vaultTables, passthroughWrapper{}, idKey, isoMapper{}, 0, sqlbuild.Dollar)
	return store, mockDB
}

func TestVaultSQL_NewTxLockVaultReader(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMock(t)

	mockDB.
		ExpectExec("INSERT INTO status (tx_id,code) VALUES ($1,$2) ON CONFLICT DO NOTHING").
		WithArgs("tx1", int64(fstore.TxStatusBusy)).
		WillReturnResult(sqlmock.NewResult(1, 1))

	_, err := store.NewTxLockVaultReader(context.Background(), "tx1", vstore.LevelDefault)
	require.NoError(t, err)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestVaultSQL_SetStatuses(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMock(t)

	mockDB.
		ExpectExec("INSERT INTO status (tx_id,code,message) VALUES ($1,$2,$3),($4,$5,$6) "+
			"ON CONFLICT (tx_id) DO UPDATE SET code = EXCLUDED.code, message = EXCLUDED.message").
		WithArgs("tx1", int64(fstore.TxStatusValid), "msg", "tx2", int64(fstore.TxStatusValid), "msg").
		WillReturnResult(sqlmock.NewResult(1, 2))

	require.NoError(t, store.SetStatuses(context.Background(), fstore.TxStatusValid, "msg", "tx1", "tx2"))
	require.NoError(t, mockDB.ExpectationsWereMet())
}

// TestVaultSQL_SetStatuses_WrapsError checks that a failed status write passes
// through the store's error wrapper, which maps a lost connection onto
// ErrConnectionLost for the committer to retry.
func TestVaultSQL_SetStatuses_WrapsError(t *testing.T) {
	t.Parallel()
	db, mockDB, err := sqlmock.New()
	require.NoError(t, err)
	mockDB.ExpectExec("INSERT INTO status").WillReturnError(errors.New("connection reset by peer"))
	wrapper := &vmock.SQLErrorWrapper{}
	wrapper.WrapErrorStub = func(err error) error { return errors.Wrap(vstore.ErrConnectionLost, err.Error()) }
	store := sqlstore.NewVaultStore(db, db, vaultTables, wrapper, idKey, isoMapper{}, 0, sqlbuild.Dollar)

	err = store.SetStatuses(context.Background(), fstore.TxStatusInvalid, "msg", "tx1")
	require.ErrorIs(t, err, vstore.ErrConnectionLost)
}

func TestVaultSQL_SetStatusesBusy(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMock(t)

	query, args, err := store.SetStatusesBusy([]driver.TxID{"tx1", "tx2"})
	require.NoError(t, err)
	require.Equal(t, "INSERT INTO status (tx_id,code) VALUES ($1,$2),($3,$4) "+
		"ON CONFLICT (tx_id) DO UPDATE SET code = EXCLUDED.code WHERE status.code <> $5", query)
	require.Equal(t, []any{"tx1", fstore.TxStatusBusy, "tx2", fstore.TxStatusBusy, fstore.TxStatusValid}, args)
}

func TestVaultSQL_UpsertStates(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMock(t)

	// exactly one write, so map iteration order cannot make this flaky
	writes := fstore.VaultWrites{
		"ns": {"k1": driver.VaultValue{Raw: []byte("v"), Version: []byte("1")}},
	}
	statements, err := store.UpsertStatements(writes, fstore.VaultMetaWrites{})
	require.NoError(t, err)
	require.Len(t, statements, 1)
	// A write of only the value keeps the stored metadata.
	require.Equal(t, "INSERT INTO state (ns,pkey,val,kversion,metadata) VALUES ($1,$2,$3,$4,$5) "+
		"ON CONFLICT (ns,pkey) DO UPDATE SET val = EXCLUDED.val, kversion = EXCLUDED.kversion", statements[0].Query)
	require.Equal(t, []any{"ns", "k1", []byte("v"), []byte("1"), []byte{}}, statements[0].Params)
}

func TestVaultSQL_SetStatusesValid(t *testing.T) {
	t.Parallel()
	store, _ := newVaultMock(t)

	query, args, err := store.SetStatusesValid([]driver.TxID{"tx1", "tx2"})
	require.NoError(t, err)
	require.Equal(t, "UPDATE status SET message = '', code = $1 WHERE tx_id IN ($2,$3)", query)
	require.Equal(t, []any{fstore.TxStatusValid, "tx1", "tx2"}, args)

	query, args, err = store.SetStatusesValid([]driver.TxID{"tx1"})
	require.NoError(t, err)
	require.Equal(t, "UPDATE status SET message = '', code = $1 WHERE tx_id IN ($2)", query)
	require.Equal(t, []any{fstore.TxStatusValid, "tx1"}, args)
}

func TestVaultSQL_QueryState(t *testing.T) {
	t.Parallel()

	stateRows := func(mockDB sqlmock.Sqlmock) *sqlmock.Rows {
		return mockDB.NewRows([]string{"pkey", "kversion", "val"})
	}

	for _, tc := range []struct {
		name  string
		query string
		args  []sqldriver.Value
		run   func(store *sqlstore.VaultStore) error
	}{
		{
			name:  "GetStates two keys",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2,$3))",
			args:  []sqldriver.Value{"ns", "k1", "k2"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetStates(context.Background(), "ns", "k1", "k2")
				return err
			},
		},
		{
			name:  "GetStates one key",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND pkey IN ($2))",
			args:  []sqldriver.Value{"ns", "k1"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetStates(context.Background(), "ns", "k1")
				return err
			},
		},
		{
			name:  "GetStateRange both bounds",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND (pkey >= $2 AND pkey < $3)) ORDER BY pkey ASC",
			args:  []sqldriver.Value{"ns", "a", "z"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetStateRange(context.Background(), "ns", vstore.KeyRange{Start: "a", End: "z"})
				return err
			},
		},
		{
			name:  "GetStateRange no bounds",
			query: "SELECT pkey, kversion, val FROM state WHERE (ns = $1 AND (1=1)) ORDER BY pkey ASC",
			args:  []sqldriver.Value{"ns"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetStateRange(context.Background(), "ns", vstore.KeyRange{})
				return err
			},
		},
		{
			name:  "GetAllStates",
			query: "SELECT pkey, kversion, val FROM state WHERE ns = $1",
			args:  []sqldriver.Value{"ns"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetAllStates(context.Background(), "ns")
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, mockDB := newVaultMock(t)
			mockDB.ExpectQuery(tc.query).WithArgs(tc.args...).WillReturnRows(stateRows(mockDB))
			require.NoError(t, tc.run(store))
			require.NoError(t, mockDB.ExpectationsWereMet())
		})
	}
}

func TestVaultSQL_GetStateMetadata(t *testing.T) {
	t.Parallel()
	store, mockDB := newVaultMock(t)

	mockDB.
		ExpectQuery("SELECT metadata, kversion FROM state WHERE (ns = $1 AND pkey = $2)").
		WithArgs("ns", "k1").
		WillReturnRows(mockDB.NewRows([]string{"metadata", "kversion"}))

	_, _, err := store.GetStateMetadata(context.Background(), "ns", "k1")
	require.NoError(t, err)
	require.NoError(t, mockDB.ExpectationsWereMet())
}

func TestVaultSQL_QueryStatus(t *testing.T) {
	t.Parallel()

	offset10, err := vstore.NewOffsetPagination(vstore.OffsetSpec{Offset: 10, PageSize: 5})
	require.NoError(t, err)
	offset0, err := vstore.NewOffsetPagination(vstore.OffsetSpec{Offset: 0, PageSize: 5})
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		query string
		args  []sqldriver.Value
		run   func(store *sqlstore.VaultStore) error
	}{
		{
			name:  "GetLast",
			query: "SELECT tx_id, code, message FROM status WHERE pos=(SELECT max(pos) FROM status WHERE code!=$1)",
			args:  []sqldriver.Value{int64(fstore.TxStatusBusy)},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetLast(context.Background())
				return err
			},
		},
		{
			name:  "GetTxStatus",
			query: "SELECT tx_id, code, message FROM status WHERE tx_id = $1",
			args:  []sqldriver.Value{"tx1"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetTxStatus(context.Background(), "tx1")
				return err
			},
		},
		{
			name:  "GetTxStatuses",
			query: "SELECT tx_id, code, message FROM status WHERE tx_id IN ($1,$2)",
			args:  []sqldriver.Value{"tx1", "tx2"},
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetTxStatuses(context.Background(), "tx1", "tx2")
				return err
			},
		},
		{
			name:  "GetAllTxStatuses none",
			query: "SELECT tx_id, code, message FROM status",
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetAllTxStatuses(context.Background(), vstore.NewNoPagination())
				return err
			},
		},
		{
			name:  "GetAllTxStatuses empty",
			query: "SELECT tx_id, code, message FROM status LIMIT 0",
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetAllTxStatuses(context.Background(), vstore.NewEmptyPagination())
				return err
			},
		},
		{
			name:  "GetAllTxStatuses offset with skip",
			query: "SELECT tx_id, code, message FROM status LIMIT 5 OFFSET 10",
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetAllTxStatuses(context.Background(), offset10)
				return err
			},
		},
		{
			name:  "GetAllTxStatuses offset without skip",
			query: "SELECT tx_id, code, message FROM status LIMIT 5",
			run: func(store *sqlstore.VaultStore) error {
				_, err := store.GetAllTxStatuses(context.Background(), offset0)
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, mockDB := newVaultMock(t)
			q := mockDB.ExpectQuery(tc.query)
			if len(tc.args) > 0 {
				q = q.WithArgs(tc.args...)
			}
			q.WillReturnRows(mockDB.NewRows([]string{"tx_id", "code", "message"}))
			require.NoError(t, tc.run(store))
			require.NoError(t, mockDB.ExpectationsWereMet())
		})
	}
}
