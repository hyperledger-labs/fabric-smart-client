/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"
	"runtime/debug"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var logger = logging.MustGetLogger()

// WriteDB is the pool a store writes through: a *sql.DB, or a wrapper such as
// the SQLite one that retries a busy database.
type WriteDB interface {
	// BeginTx starts a transaction, as [sql.DB.BeginTx] does.
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
	// ExecContext runs query without returning rows, as [sql.DB.ExecContext] does.
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	// Close closes the pool, as [sql.DB.Close] does.
	Close() error
}

// InitSchema runs schemas in one transaction under ctx.
func InitSchema(ctx context.Context, db WriteDB, schemas ...string) (err error) {
	logger.Debug("creating tables")
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && tx != nil {
			if err := tx.Rollback(); err != nil {
				logger.Errorf("failed to rollback [%s][%s]", err, debug.Stack())
			}
		}
	}()
	for _, schema := range schemas {
		logger.Debug(schema)
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			return errors.Wrapf(err, "error creating schema: %s", schema)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return err
}

// QueryUniqueContext runs query on db and scans the single column of its first row into a T.
// If query returns no row, it returns the zero value of T and a nil error.
func QueryUniqueContext[T any](ctx context.Context, db *sql.DB, query string, args ...any) (T, error) {
	logger.Debug(query, args)
	row := db.QueryRowContext(ctx, query, args...)
	var result T
	var err error
	if err = row.Scan(&result); err != nil && errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	return result, err
}

// NewIterator returns an iterator over rows that decodes each row with scan.
//
// Next returns (nil, nil) once the result set is exhausted, and (nil, err) when
// reading rows failed, for example because the connection broke mid-result, so
// a truncated result is never mistaken for a complete one. The error is the
// driver's own, not mapped by a driver.SQLErrorWrapper; use
// NewWrappedIteratorWithCancel when callers match the storage driver sentinels.
// Close releases the underlying rows and must be called.
func NewIterator[V any](rows *sql.Rows, scan func(*V) error) iterators.Iterator[*V] {
	return &rowIterator[V]{rows: rows, scan: scan}
}

// NewWrappedIteratorWithCancel is NewIterator with every error from reading or
// scanning a row passed through errorWrapper, so callers can match the
// backend-independent sentinels of the storage driver package, such as
// driver.ErrConnectionLost for a connection lost mid-result. The rows are
// queried under a context that cancel releases, such as one from QueryTimeout.Context. Close
// closes the rows, then calls cancel. The deadline covers reading the rows too:
// once it expires, Next returns an error wrapping context.DeadlineExceeded.
func NewWrappedIteratorWithCancel[V any](rows *sql.Rows, scan func(*V) error, errorWrapper driver.SQLErrorWrapper, cancel context.CancelFunc) iterators.Iterator[*V] {
	return &rowIterator[V]{rows: rows, scan: scan, errorWrapper: errorWrapper, cancel: cancel}
}

type rowIterator[V any] struct {
	rows         *sql.Rows
	scan         func(*V) error
	errorWrapper driver.SQLErrorWrapper
	cancel       context.CancelFunc
}

func (it *rowIterator[V]) Close() {
	_ = it.rows.Close()
	// After the rows are closed: cancelling first would end the query while
	// database/sql drains the unread rows, and pgx would drop the connection.
	if it.cancel != nil {
		it.cancel()
	}
}

func (it *rowIterator[V]) Next() (*V, error) {
	if !it.rows.Next() {
		return nil, it.wrap(it.rows.Err())
	}
	var r V
	err := it.scan(&r)
	return &r, it.wrap(err)
}

func (it *rowIterator[V]) wrap(err error) error {
	if err == nil || it.errorWrapper == nil {
		return err
	}
	return it.errorWrapper.WrapError(err)
}
