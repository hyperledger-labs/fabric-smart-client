/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

var logger = logging.MustGetLogger()

type DBTransaction interface {
	Commit() error
	Rollback() error
}

// BaseDB runs at most one transaction at a time: BeginUpdate opens it and
// blocks while another is open, Commit or Discard ends it.
type BaseDB[T DBTransaction] struct {
	// Txn is the open transaction, the zero value when none is open.
	Txn            T
	newTransaction func() (T, error)
	// txnLock serializes BeginUpdate, Commit and Discard; IsTxnNil and the
	// stores built on BaseDB read Txn and open without it.
	txnLock sync.Mutex
	// txLock is held from BeginUpdate until Commit or Discard.
	txLock sync.Mutex
	open   bool
	zero   T
}

func NewBaseDB[T DBTransaction](newTransaction func() (T, error)) *BaseDB[T] {
	return &BaseDB[T]{newTransaction: newTransaction}
}

func (db *BaseDB[T]) BeginUpdate() error {
	logger.Debugf("begin db transaction")
	db.txLock.Lock()
	db.txnLock.Lock()
	defer db.txnLock.Unlock()
	// Release txLock unless the transaction opened, also if newTransaction
	// panics.
	opened := false
	defer func() {
		if !opened {
			db.txLock.Unlock()
		}
	}()

	if db.open {
		return errors.New("previous commit in progress")
	}

	tx, err := db.newTransaction()
	if err != nil {
		return errors.Wrap(err, "error starting db transaction")
	}
	db.Txn = tx
	db.open = true
	opened = true

	return nil
}

func (db *BaseDB[T]) Commit() error {
	logger.Debugf("commit db transaction")
	db.txnLock.Lock()
	defer db.txnLock.Unlock()

	if !db.open {
		return errors.New("no commit in progress")
	}
	defer db.txLock.Unlock()

	// End the transaction before calling into it, so that a panic in tx leaves
	// the DB ready for the next BeginUpdate.
	tx := db.Txn
	db.Txn, db.open = db.zero, false
	err := tx.Commit()
	if err != nil {
		return errors.Wrap(err, "could not commit transaction")
	}

	return nil
}

// IsTxnNil reports whether no transaction is open.
func (db *BaseDB[T]) IsTxnNil() bool {
	return !db.open
}

func (db *BaseDB[T]) Discard() error {
	logger.Debug("rollback db transaction")
	db.txnLock.Lock()
	defer db.txnLock.Unlock()

	if !db.open {
		return errors.New("no commit in progress")
	}
	defer db.txLock.Unlock()
	tx := db.Txn
	db.Txn, db.open = db.zero, false
	err := tx.Rollback()
	if err != nil {
		logger.Debugf("error rolling back (ignoring): %s", err.Error())
		return nil
	}

	return nil
}
