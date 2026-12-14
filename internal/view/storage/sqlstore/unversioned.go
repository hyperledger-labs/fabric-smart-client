/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	stdmaps "maps"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

var logger = logging.MustGetLogger()

type KeyValueStore struct {
	writeDB sqlstore.WriteDB
	readDB  *sql.DB
	table   string

	errorWrapper driver.SQLErrorWrapper
	timeout      sqlstore.QueryTimeout
	placeholder  sqlbuild.Placeholder
}

// Table returns the name of the store's table.
func (db *KeyValueStore) Table() string { return db.table }

// WriteDB returns the pool the store writes through.
func (db *KeyValueStore) WriteDB() sqlstore.WriteDB { return db.writeDB }

// ReadDB returns the pool the store reads through.
func (db *KeyValueStore) ReadDB() *sql.DB { return db.readDB }

// ErrorWrapper returns the mapper of the store's driver errors.
func (db *KeyValueStore) ErrorWrapper() driver.SQLErrorWrapper { return db.errorWrapper }

// NewKeyValueStore returns a key-value store over table, reading through readDB
// and writing through writeDB. Its queries write their parameters in style
// placeholder, which the database must bind. timeout bounds each statement.
func NewKeyValueStore(writeDB sqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout sqlstore.QueryTimeout, placeholder sqlbuild.Placeholder) *KeyValueStore {
	return &KeyValueStore{
		readDB:       readDB,
		writeDB:      writeDB,
		table:        table,
		errorWrapper: errorWrapper,
		timeout:      timeout,
		placeholder:  placeholder,
	}
}

func hasKeysCondition(ns driver.Namespace, keys ...driver.PKey) sqlbuild.Condition {
	if len(keys) == 1 {
		return sqlbuild.And(sqlbuild.Eq("ns", ns), sqlbuild.Eq("pkey", []byte(keys[0])))
	}
	pkeys := make([][]byte, len(keys))
	for i, k := range keys {
		pkeys[i] = []byte(k)
	}
	return sqlbuild.And(sqlbuild.Eq("ns", ns), sqlbuild.In("pkey", pkeys...))
}

func (db *KeyValueStore) GetStateRangeScanIterator(ctx context.Context, ns driver.Namespace, r driver.KeyRange) (iterators.Iterator[*driver.UnversionedRead], error) {
	conds := []sqlbuild.Condition{sqlbuild.Eq("ns", ns)}
	if len(r.Start) != 0 {
		conds = append(conds, sqlbuild.Gte("pkey", []byte(r.Start)))
	}
	if len(r.End) != 0 {
		conds = append(conds, sqlbuild.Lt("pkey", []byte(r.End)))
	}
	query, params := sqlbuild.NewWith(db.placeholder).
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
	return sqlstore.NewWrappedIteratorWithCancel(rows, func(r *driver.UnversionedRead) error { return rows.Scan(&r.Key, &r.Raw) }, db.errorWrapper, cancel), nil
}

func (db *KeyValueStore) GetState(ctx context.Context, namespace driver.Namespace, key driver.PKey) (driver.RawValue, error) {
	query, params := sqlbuild.NewWith(db.placeholder).
		WriteString("SELECT val FROM " + db.table).
		WriteWhere(hasKeysCondition(namespace, key)).
		Build()
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	return sqlstore.QueryUniqueContext[driver.RawValue](ctx, db.readDB, query, params...)
}

func (db *KeyValueStore) GetStateSetIterator(ctx context.Context, ns driver.Namespace, keys ...driver.PKey) (iterators.Iterator[*driver.UnversionedRead], error) {
	if len(keys) == 0 {
		return iterators.Empty[*driver.UnversionedRead](), nil
	}
	query, params := sqlbuild.NewWith(db.placeholder).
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

func (db *KeyValueStore) DeleteState(ctx context.Context, ns driver.Namespace, key driver.PKey) error {
	if errs := db.DeleteStates(ctx, ns, key); errs != nil {
		return errs[key]
	}
	return nil
}

func (db *KeyValueStore) DeleteStates(ctx context.Context, namespace driver.Namespace, keys ...driver.PKey) map[driver.PKey]error {
	if len(namespace) == 0 {
		return repeatValue(keys, errors.New("ns or key is empty"))
	}
	query, params := sqlbuild.NewWith(db.placeholder).
		WriteString("DELETE FROM " + db.table).
		WriteWhere(hasKeysCondition(namespace, keys...)).
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	_, execErr := db.writeDB.ExecContext(ctx, query, params...)
	if execErr != nil {
		errs := make(map[driver.PKey]error)
		for _, key := range keys {
			errs[key] = errors.Wrapf(db.errorWrapper.WrapError(execErr), "could not deleteOp val for key [%s]", key)
		}
		return errs
	}
	return nil
}

func (db *KeyValueStore) SetState(ctx context.Context, ns driver.Namespace, pkey driver.PKey, value driver.RawValue) error {
	if errs := db.SetStates(ctx, ns, map[driver.PKey]driver.RawValue{pkey: value}); errs != nil {
		return errs[pkey]
	}
	return nil
}

func (db *KeyValueStore) SetStates(ctx context.Context, ns driver.Namespace, kvs map[driver.PKey]driver.RawValue) map[driver.PKey]error {
	upserted := make(map[driver.PKey]driver.RawValue, len(kvs))
	deleted := make([]driver.PKey, 0, len(kvs))
	for pkey, val := range kvs {
		if len(val) == 0 {
			logger.DebugfContext(ctx, "set key [%s:%s] to nil value, will be deleted instead", ns, pkey)
			deleted = append(deleted, pkey)
		} else {
			logger.DebugfContext(ctx, "set state [%s,%s]", ns, pkey)
			upserted[pkey] = append([]byte(nil), val...)
		}
	}

	errs := make(map[driver.PKey]error)
	if len(deleted) > 0 {
		stdmaps.Copy(errs, db.DeleteStates(ctx, ns, deleted...))
	}
	if len(upserted) > 0 {
		stdmaps.Copy(errs, db.upsertStates(ctx, ns, upserted))
	}
	return errs
}

func (db *KeyValueStore) upsertStates(ctx context.Context, ns driver.Namespace, vals map[driver.PKey]driver.RawValue) map[driver.PKey]error {
	rows := make([]sqlbuild.Tuple, 0, len(vals))
	for pkey, val := range vals {
		rows = append(rows, sqlbuild.Tuple{ns, []byte(pkey), val})
	}
	query, params := sqlbuild.NewWith(db.placeholder).
		WriteString("INSERT INTO " + db.table + " (ns,pkey,val) VALUES ").
		WriteTuples(rows).
		WriteString(" ON CONFLICT (ns, pkey) DO UPDATE SET val = EXCLUDED.val").
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	if _, execErr := db.writeDB.ExecContext(ctx, query, params...); execErr != nil {
		return repeatValue(slices.Collect(stdmaps.Keys(vals)), errors.Wrap(db.errorWrapper.WrapError(execErr), "could not upsert"))
	}
	return nil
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
func (db *KeyValueStore) CreateSchema(ctx context.Context) error {
	return sqlstore.InitSchema(ctx, db.writeDB, db.schema())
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

func repeatValue[K comparable, V any](keys []K, val V) map[K]V {
	res := make(map[K]V, len(keys))
	for _, k := range keys {
		res[k] = val
	}
	return res
}
