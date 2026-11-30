/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeTransaction struct {
	commitErr   error
	rollbackErr error
	panics      bool
	committed   bool
	rolledBack  bool
}

func (f *fakeTransaction) Commit() error {
	if f.panics {
		panic("commit")
	}
	f.committed = true
	return f.commitErr
}

func (f *fakeTransaction) Rollback() error {
	if f.panics {
		panic("rollback")
	}
	f.rolledBack = true
	return f.rollbackErr
}

func TestBaseDB_TransactionLifecycle(t *testing.T) {
	t.Parallel()

	newTxn := func() (*fakeTransaction, error) {
		return &fakeTransaction{}, nil
	}

	t.Run("begin and commit", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		require.True(t, db.IsTxnNil())

		err := db.BeginUpdate()
		require.NoError(t, err)
		require.False(t, db.IsTxnNil())

		err = db.Commit()
		require.NoError(t, err)
		require.True(t, db.IsTxnNil())
	})

	t.Run("begin and discard", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)

		err = db.Discard()
		require.NoError(t, err)
		require.True(t, db.IsTxnNil())
	})

	t.Run("multiple sequential transactions", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		for i := range 3 {
			err := db.BeginUpdate()
			require.NoError(t, err)

			if i%2 == 0 {
				err = db.Commit()
			} else {
				err = db.Discard()
			}
			require.NoError(t, err)
		}
	})
}

func TestBaseDB_Errors(t *testing.T) {
	t.Parallel()

	t.Run("begin fails", func(t *testing.T) {
		t.Parallel()
		expectedErr := errors.New("creation failed")
		newTxn := func() (*fakeTransaction, error) {
			return nil, expectedErr
		}
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.Error(t, err)
		require.Contains(t, err.Error(), "error starting db transaction")
	})

	t.Run("commit fails", func(t *testing.T) {
		t.Parallel()
		expectedErr := errors.New("commit failed")
		newTxn := func() (*fakeTransaction, error) {
			return &fakeTransaction{commitErr: expectedErr}, nil
		}
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)

		err = db.Commit()
		require.Error(t, err)
		require.Contains(t, err.Error(), "could not commit transaction")
		require.True(t, db.IsTxnNil()) // State cleaned up even on error
	})

	t.Run("panic in the transaction ends it", func(t *testing.T) {
		t.Parallel()
		for name, end := range map[string]func(*BaseDB[*fakeTransaction]) error{
			"commit":  (*BaseDB[*fakeTransaction]).Commit,
			"discard": (*BaseDB[*fakeTransaction]).Discard,
		} {
			panics := true
			db := NewBaseDB(func() (*fakeTransaction, error) {
				return &fakeTransaction{panics: panics}, nil
			})
			require.NoError(t, db.BeginUpdate(), name)
			require.Panics(t, func() { _ = end(db) }, name)

			require.True(t, db.IsTxnNil(), name)
			panics = false
			require.NoError(t, db.BeginUpdate(), name)
			require.NoError(t, db.Commit(), name)
		}
	})

	t.Run("panic in newTransaction releases the lock", func(t *testing.T) {
		t.Parallel()
		panics := true
		db := NewBaseDB(func() (*fakeTransaction, error) {
			if panics {
				panic("begin")
			}
			return &fakeTransaction{}, nil
		})
		require.Panics(t, func() { _ = db.BeginUpdate() })

		panics = false
		done := make(chan error, 1)
		go func() { done <- db.BeginUpdate() }()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("BeginUpdate blocked after a panic in newTransaction")
		}
		require.NoError(t, db.Commit())
	})

	t.Run("commit without begin", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(func() (*fakeTransaction, error) {
			return &fakeTransaction{}, nil
		})

		err := db.Commit()
		require.ErrorContains(t, err, "no commit in progress")
		require.NoError(t, db.BeginUpdate()) // txLock is still usable
		require.NoError(t, db.Commit())
	})

	t.Run("discard without begin", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(func() (*fakeTransaction, error) {
			return &fakeTransaction{}, nil
		})

		err := db.Discard()
		require.Error(t, err)
		require.Contains(t, err.Error(), "no commit in progress")
	})

	t.Run("discard ignores rollback errors", func(t *testing.T) {
		t.Parallel()
		newTxn := func() (*fakeTransaction, error) {
			return &fakeTransaction{rollbackErr: errors.New("rollback failed")}, nil
		}
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)

		err = db.Discard()
		require.NoError(t, err) // Error is ignored
	})
}

func TestBaseDB_StateManagement(t *testing.T) {
	t.Parallel()

	newTxn := func() (*fakeTransaction, error) {
		return &fakeTransaction{}, nil
	}

	t.Run("commit cleans up state", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)
		require.False(t, db.IsTxnNil())

		err = db.Commit()
		require.NoError(t, err)
		require.True(t, db.IsTxnNil())

		// Can start new transaction
		err = db.BeginUpdate()
		require.NoError(t, err)
		_ = db.Discard()
	})

	t.Run("discard cleans up state", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)

		err = db.Discard()
		require.NoError(t, err)
		require.True(t, db.IsTxnNil())

		// Can start new transaction
		err = db.BeginUpdate()
		require.NoError(t, err)
		_ = db.Discard()
	})

	t.Run("commit and discard are mutually exclusive", func(t *testing.T) {
		t.Parallel()
		db := NewBaseDB(newTxn)

		err := db.BeginUpdate()
		require.NoError(t, err)

		err = db.Commit()
		require.NoError(t, err)

		// Discard after commit fails
		err = db.Discard()
		require.Error(t, err)
	})
}

// TestBaseDB_BeginUpdateWaitsForOpenTransaction checks that a second
// BeginUpdate blocks until the open transaction ends, then succeeds.
func TestBaseDB_BeginUpdateWaitsForOpenTransaction(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*BaseDB[*fakeTransaction]) error{
		"commit":  (*BaseDB[*fakeTransaction]).Commit,
		"discard": (*BaseDB[*fakeTransaction]).Discard,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := NewBaseDB(func() (*fakeTransaction, error) { return &fakeTransaction{}, nil })
			require.NoError(t, db.BeginUpdate())

			second := make(chan error, 1)
			go func() { second <- db.BeginUpdate() }()
			select {
			case err := <-second:
				t.Fatalf("second BeginUpdate returned [%v] while a transaction is open", err)
			case <-time.After(50 * time.Millisecond):
			}

			require.NoError(t, end(db))
			require.NoError(t, <-second)
			require.NoError(t, db.Commit())
		})
	}
}
