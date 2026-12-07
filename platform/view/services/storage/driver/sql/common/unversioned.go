/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"context"
	"database/sql"
	"fmt"
	stdmaps "maps"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/maps"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	cdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
)

var logger = logging.MustGetLogger()

type dbTransaction interface {
	Exec(query string, args ...any) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type KeyValueStore struct {
	*common.BaseDB[*sql.Tx]
	writeDB WriteDB
	readDB  *sql.DB
	table   string

	errorWrapper driver.SQLErrorWrapper
	timeout      QueryTimeout
	placeholder  Placeholder
}

// NewKeyValueStore returns a key-value store over table, reading through readDB
// and writing through writeDB. Its queries write their parameters in style
// placeholder, which the database must bind. timeout bounds each statement; the
// transaction of BeginUpdate has no deadline of its own.
func NewKeyValueStore(writeDB WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout QueryTimeout, placeholder Placeholder) *KeyValueStore {
	return &KeyValueStore{
		BaseDB:       common.NewBaseDB(func() (*sql.Tx, error) { return writeDB.Begin() }),
		readDB:       readDB,
		writeDB:      writeDB,
		table:        table,
		errorWrapper: errorWrapper,
		timeout:      timeout,
		placeholder:  placeholder,
	}
}

func hasKeysCondition(ns cdriver.Namespace, keys ...cdriver.PKey) sqlbuild.Condition {
	if len(keys) == 1 {
		return sqlbuild.And(sqlbuild.Eq("ns", ns), sqlbuild.Eq("pkey", []byte(keys[0])))
	}
	pkeys := make([][]byte, len(keys))
	for i, k := range keys {
		pkeys[i] = []byte(k)
	}
	return sqlbuild.And(sqlbuild.Eq("ns", ns), sqlbuild.In("pkey", pkeys...))
}

func (db *KeyValueStore) GetStateRangeScanIterator(ctx context.Context, ns cdriver.Namespace, startKey, endKey cdriver.PKey) (iterators.Iterator[*driver.UnversionedRead], error) {
	conds := []sqlbuild.Condition{sqlbuild.Eq("ns", ns)}
	if len(startKey) != 0 {
		conds = append(conds, sqlbuild.Gte("pkey", []byte(startKey)))
	}
	if len(endKey) != 0 {
		conds = append(conds, sqlbuild.Lt("pkey", []byte(endKey)))
	}
	query, params := newBuilder(db.placeholder).
		WriteString("SELECT pkey, val FROM " + db.table).
		WriteWhere(sqlbuild.And(conds...)).
		WriteString(" ORDER BY pkey ASC").
		Build()
	logger.Debug(query, params)

	return db.queryReads(ctx, query, params...)
}

// queryReads runs query on the read pool and returns an iterator over its
// (pkey, val) rows, which keeps the statement's deadline until it is closed.
func (db *KeyValueStore) queryReads(ctx context.Context, query string, params ...any) (iterators.Iterator[*driver.UnversionedRead], error) {
	ctx, cancel := db.timeout.Context(ctx)
	rows, err := db.readDB.QueryContext(ctx, query, params...)
	if err != nil {
		cancel()
		return nil, errors.Wrapf(db.errorWrapper.WrapError(err), "query error: %s", query)
	}
	return NewWrappedIteratorWithCancel(rows, func(r *driver.UnversionedRead) error { return rows.Scan(&r.Key, &r.Raw) }, db.errorWrapper, cancel), nil
}

func (db *KeyValueStore) GetState(ctx context.Context, namespace cdriver.Namespace, key cdriver.PKey) (driver.UnversionedValue, error) {
	query, params := newBuilder(db.placeholder).
		WriteString("SELECT val FROM " + db.table).
		WriteWhere(hasKeysCondition(namespace, key)).
		Build()
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	return QueryUniqueContext[driver.UnversionedValue](ctx, db.readDB, query, params...)
}

func (db *KeyValueStore) GetStateSetIterator(ctx context.Context, ns cdriver.Namespace, keys ...cdriver.PKey) (iterators.Iterator[*driver.UnversionedRead], error) {
	if len(keys) == 0 {
		return iterators.Empty[*driver.UnversionedRead](), nil
	}
	query, params := newBuilder(db.placeholder).
		WriteString("SELECT pkey, val FROM " + db.table).
		WriteWhere(hasKeysCondition(ns, keys...)).
		Build()
	logger.Debug(query[:min(30, len(query))] + "...")

	return db.queryReads(ctx, query, params...)
}

func (db *KeyValueStore) Close() error {
	logger.Info("closing database")
	err := db.writeDB.Close()
	if err != nil {
		return errors.Wrap(err, "could not close DB")
	}
	return nil
}

func (db *KeyValueStore) DeleteState(ctx context.Context, ns cdriver.Namespace, key cdriver.PKey) error {
	return db.DeleteStateWithTx(ctx, db.Txn, ns, key)
}

func (db *KeyValueStore) DeleteStateWithTx(ctx context.Context, tx dbTransaction, ns cdriver.Namespace, key cdriver.PKey) error {
	if errs := db.DeleteStatesWithTx(ctx, tx, ns, key); errs != nil {
		return errs[key]
	}
	return nil
}

func (db *KeyValueStore) DeleteStates(ctx context.Context, namespace cdriver.Namespace, keys ...cdriver.PKey) map[cdriver.PKey]error {
	return db.DeleteStatesWithTx(ctx, db.Txn, namespace, keys...)
}

func (db *KeyValueStore) DeleteStatesWithTx(ctx context.Context, tx dbTransaction, namespace cdriver.Namespace, keys ...cdriver.PKey) map[cdriver.PKey]error {
	if db.IsTxnNil() {
		logger.Debug("no ongoing transaction. Using db")
		tx = db.writeDB
	}

	if len(namespace) == 0 {
		return maps.RepeatValue(keys, errors.New("ns or key is empty"))
	}
	query, params := newBuilder(db.placeholder).
		WriteString("DELETE FROM " + db.table).
		WriteWhere(hasKeysCondition(namespace, keys...)).
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	_, execErr := tx.ExecContext(ctx, query, params...)
	if execErr != nil {
		errs := make(map[cdriver.PKey]error)
		for _, key := range keys {
			errs[key] = errors.Wrapf(db.errorWrapper.WrapError(execErr), "could not deleteOp val for key [%s]", key)
		}
		return errs
	}
	return nil
}

func (db *KeyValueStore) SetState(ctx context.Context, ns cdriver.Namespace, pkey cdriver.PKey, value driver.UnversionedValue) error {
	return db.SetStateWithTx(ctx, db.Txn, ns, pkey, value)
}

func (db *KeyValueStore) SetStates(ctx context.Context, ns cdriver.Namespace, kvs map[cdriver.PKey]driver.UnversionedValue) map[cdriver.PKey]error {
	return db.SetStatesWithTx(ctx, db.Txn, ns, kvs)
}

func (db *KeyValueStore) SetStateWithTx(ctx context.Context, tx dbTransaction, ns cdriver.Namespace, pkey cdriver.PKey, value driver.UnversionedValue) error {
	if errs := db.SetStatesWithTx(ctx, tx, ns, map[cdriver.PKey]driver.UnversionedValue{pkey: value}); errs != nil {
		return errs[pkey]
	}
	return nil
}

func (db *KeyValueStore) SetStatesWithTx(ctx context.Context, tx dbTransaction, ns cdriver.Namespace, kvs map[cdriver.PKey]driver.UnversionedValue) map[cdriver.PKey]error {
	if db.IsTxnNil() {
		logger.Debug("No ongoing transaction. Using db")
		tx = db.writeDB
	}

	upserted := make(map[cdriver.PKey]driver.UnversionedValue, len(kvs))
	deleted := make([]cdriver.PKey, 0, len(kvs))
	for pkey, val := range kvs {
		if len(val) == 0 {
			logger.DebugfContext(ctx, "set key [%s:%s] to nil value, will be deleted instead", ns, pkey)
			deleted = append(deleted, pkey)
		} else {
			logger.DebugfContext(ctx, "set state [%s,%s]", ns, pkey)
			upserted[pkey] = append([]byte(nil), val...)
		}
	}

	errs := make(map[cdriver.PKey]error)
	if len(deleted) > 0 {
		stdmaps.Copy(errs, db.DeleteStatesWithTx(ctx, tx, ns, deleted...))
	}
	if len(upserted) > 0 {
		stdmaps.Copy(errs, db.upsertStatesWithTx(ctx, tx, ns, upserted))
	}
	return errs
}

func (db *KeyValueStore) upsertStatesWithTx(ctx context.Context, tx dbTransaction, ns cdriver.Namespace, vals map[cdriver.PKey]driver.UnversionedValue) map[cdriver.PKey]error {
	rows := make([]sqlbuild.Tuple, 0, len(vals))
	for pkey, val := range vals {
		rows = append(rows, sqlbuild.Tuple{ns, []byte(pkey), val})
	}
	query, params := newBuilder(db.placeholder).
		WriteString("INSERT INTO " + db.table + " (ns,pkey,val) VALUES ").
		WriteTuples(rows).
		WriteString(" ON CONFLICT (ns, pkey) DO UPDATE SET val = EXCLUDED.val").
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	if _, execErr := tx.ExecContext(ctx, query, params...); execErr != nil {
		return maps.RepeatValue(maps.Keys(vals), errors.Wrap(db.errorWrapper.WrapError(execErr), "could not upsert"))
	}
	return nil
}

func (db *KeyValueStore) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return db.Txn.ExecContext(ctx, query, args...)
}

func (db *KeyValueStore) Stats() any {
	if db.readDB != nil {
		return db.readDB.Stats()
	}
	return nil
}

// CreateSchema creates the key-value table if it does not exist, with primary
// key (ns, pkey). A table created by an older version, whose primary key is
// (pkey, ns), is reordered by the Postgres and SQLite stores that wrap this one.
func (db *KeyValueStore) CreateSchema() error {
	return InitSchema(db.writeDB, db.schema())
}

// StoreName returns the table name; it identifies the store in the versions table.
func (db *KeyValueStore) StoreName() string { return db.table }

// Steps returns the store's schema steps. Step 1 creates the table if it does
// not exist; the Postgres and SQLite stores that wrap this one add the
// primary-key reorder to it.
func (db *KeyValueStore) Steps() []migrate.Step {
	return []migrate.Step{{Version: 1, Name: "create table", SQL: []string{db.schema()}}}
}

func (db *KeyValueStore) schema() string {
	return fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		ns TEXT NOT NULL,
		pkey BYTEA NOT NULL,
		val BYTEA NOT NULL DEFAULT '',
		PRIMARY KEY (ns, pkey)
	);`, db.table)
}
