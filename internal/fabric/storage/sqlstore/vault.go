/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/gob"
	"maps"
	"slices"
	"sync"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

var logger = logging.MustGetLogger()

type VaultTables struct {
	StateTable  string
	StatusTable string
}

// NewVaultTables names the vault's tables with table: suffix "vstate" for the
// states and "vstatus" for the transaction statuses.
func NewVaultTables(table vsqlstore.TableName) (VaultTables, error) {
	state, err := table("vstate")
	if err != nil {
		return VaultTables{}, err
	}
	status, err := table("vstatus")
	if err != nil {
		return VaultTables{}, err
	}
	return VaultTables{StateTable: state, StatusTable: status}, nil
}

// KeyEncoder converts a state key into the query parameter bound to the pkey
// column of the state table. Point lookups and range scans compare the bound
// parameter with the stored column, so the encoding must be injective and the
// column must order encoded keys bytewise, as Fabric orders keys. Composite keys
// contain U+0000, so the column type must accept it.
type KeyEncoder func(vstore.PKey) any

// NewVaultStore creates a VaultStore. Its read and write queries write their
// parameters in style placeholder, which the database must bind. encodeKey
// converts each state key before it is bound to a query; stored keys are scanned
// back into strings unchanged. timeout bounds each statement; a backend's Store
// applies it to its whole write transaction.
func NewVaultStore(writeDB vsqlstore.WriteDB, readDB *sql.DB, tables VaultTables, errorWrapper vstore.SQLErrorWrapper, encodeKey KeyEncoder, il isqlstore.IsolationLevelMapper, timeout vsqlstore.QueryTimeout, placeholder sqlbuild.Placeholder) *VaultStore {
	return &VaultStore{
		vaultReader: &vaultReader{
			readDB:       readDB,
			encodeKey:    encodeKey,
			tables:       tables,
			errorWrapper: errorWrapper,
			timeout:      timeout,
			placeholder:  placeholder,
		},
		tables:       tables,
		errorWrapper: errorWrapper,
		readDB:       readDB,
		writeDB:      writeDB,
		il:           il,
		Timeout:      timeout,
	}
}

// VaultStore is the SQL vault shared by the SQLite and Postgres drivers. It stores each key's
// metadata as protobuf [fabricpb.VaultMetadata] and opens only once its contract step 2 (see
// [VaultStore.MetadataToProtobuf]) has run; readers also accept the gob metadata stored before.
type VaultStore struct {
	*vaultReader
	tables       VaultTables
	errorWrapper vstore.SQLErrorWrapper
	readDB       *sql.DB
	writeDB      vsqlstore.WriteDB
	GlobalLock   sync.RWMutex
	il           isqlstore.IsolationLevelMapper
	// Timeout bounds each statement of the store, and the write transaction of a
	// backend's Store as a whole.
	Timeout vsqlstore.QueryTimeout
}

func (s *VaultStore) NewTxLockVaultReader(ctx context.Context, txID driver.TxID, isolationLevel vstore.IsolationLevel) (fstore.LockedVaultReader, error) {
	logger.DebugfContext(ctx, "acquire tx id lock for [%s]", txID)

	// Ignore conflicts in case replicas create the same entry when receiving the envelope
	query, params := sqlbuild.NewWith(s.placeholder).
		WriteString("INSERT INTO " + s.tables.StatusTable + " (tx_id,code) VALUES ").
		WriteTuples([]sqlbuild.Tuple{{txID, fstore.TxStatusBusy}}).
		WriteString(" ON CONFLICT DO NOTHING").
		Build()
	logger.Debug(query, params)

	if err := s.exec(ctx, query, params...); err != nil {
		return nil, s.errorWrapper.WrapError(err)
	}

	return newTxVaultReader(func() (*vaultReader, releaseFunc, error) {
		return s.buildTxLockVaultReader(ctx, isolationLevel)
	}), nil
}

func (s *VaultStore) buildTxLockVaultReader(ctx context.Context, isolationLevel vstore.IsolationLevel) (*vaultReader, releaseFunc, error) {
	il, err := s.il.Map(isolationLevel)
	if err != nil {
		return nil, nil, err
	}
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{
		Isolation: il,
		ReadOnly:  true,
	})
	if err != nil {
		return nil, nil, s.errorWrapper.WrapError(err)
	}
	// The transaction lasts the whole endorsement, so it has no deadline; each
	// statement in it has the query timeout.
	return &vaultReader{
		readDB:       tx,
		encodeKey:    s.encodeKey,
		tables:       s.tables,
		errorWrapper: s.errorWrapper,
		timeout:      s.Timeout,
		placeholder:  s.placeholder,
	}, tx.Commit, nil
}

func (s *VaultStore) NewGlobalLockVaultReader(ctx context.Context) (fstore.LockedVaultReader, error) {
	logger.DebugfContext(ctx, "start acquire global lock")
	defer logger.DebugfContext(ctx, "end acquire global lock")
	return newTxVaultReader(s.buildGlobalLockVaultReader), nil
}

func (s *VaultStore) buildGlobalLockVaultReader() (*vaultReader, releaseFunc, error) {
	s.GlobalLock.Lock()
	release := func() error {
		s.GlobalLock.Unlock()
		return nil
	}
	return &vaultReader{
		readDB:       s.readDB,
		encodeKey:    s.encodeKey,
		tables:       s.tables,
		errorWrapper: s.errorWrapper,
		timeout:      s.Timeout,
		placeholder:  s.placeholder,
	}, release, nil
}

// SetStatuses sets code and message for every transaction in txIDs. A Busy code does not
// replace a Valid status, so a committed transaction stays committed.
func (s *VaultStore) SetStatuses(ctx context.Context, code fstore.TxStatusCode, message string, txIDs ...driver.TxID) error {
	s.GlobalLock.RLock()
	defer s.GlobalLock.RUnlock()

	if len(txIDs) == 0 {
		return errors.Wrap(sqlbuild.ErrNoValues, "failed to build query")
	}
	rows := make([]sqlbuild.Tuple, len(txIDs))
	for i, txID := range txIDs {
		rows[i] = sqlbuild.Tuple{txID, code, message}
	}

	b := sqlbuild.NewWith(s.placeholder).
		WriteString("INSERT INTO " + s.tables.StatusTable + " (tx_id,code,message) VALUES ").
		WriteTuples(rows).
		WriteString(" ON CONFLICT (tx_id) DO UPDATE SET code = EXCLUDED.code, message = EXCLUDED.message")
	if code == fstore.TxStatusBusy {
		s.keepValid(b)
	}
	query, params := b.Build()

	logger.Debug(query, params)

	if err := s.exec(ctx, query, params...); err != nil {
		return errors.Wrapf(s.errorWrapper.WrapError(err), "failed updating statuses for %d txids", len(txIDs))
	}
	return nil
}

// exec runs one statement on the write pool under the store's query timeout.
func (s *VaultStore) exec(ctx context.Context, query string, params ...any) error {
	ctx, cancel := s.Timeout.Context(ctx)
	defer cancel()
	_, err := s.writeDB.ExecContext(ctx, query, params...)
	return err
}

// SetStatusesBusy builds an INSERT ... ON CONFLICT DO UPDATE statement that marks all
// transactions in txIDs as Busy in the status table, except those already Valid. It
// returns the SQL query string and the corresponding argument slice ready for
// execution, or ErrNoValues if txIDs is empty.
func (s *VaultStore) SetStatusesBusy(txIDs []driver.TxID) (string, []any, error) {
	if len(txIDs) == 0 {
		return "", nil, sqlbuild.ErrNoValues
	}
	rows := make([]sqlbuild.Tuple, len(txIDs))
	for i, txID := range txIDs {
		rows[i] = sqlbuild.Tuple{txID, fstore.TxStatusBusy}
	}

	b := sqlbuild.NewWith(s.placeholder).
		WriteString("INSERT INTO " + s.tables.StatusTable + " (tx_id,code) VALUES ").
		WriteTuples(rows).
		WriteString(" ON CONFLICT (tx_id) DO UPDATE SET code = EXCLUDED.code")
	s.keepValid(b)
	query, params := b.Build()
	return query, params, nil
}

// keepValid restricts the ON CONFLICT DO UPDATE clause written to b to rows that are
// not Valid.
func (s *VaultStore) keepValid(b *sqlbuild.Builder) {
	b.WriteString(" WHERE " + s.tables.StatusTable + ".code <> ").WriteParam(fstore.TxStatusValid)
}

// maxRowsPerUpsert bounds the rows of one upsert statement, well below the
// parameters SQLite (32766) and Postgres (65535) bind in one statement. The
// "Query timeout" section of docs/configuration.md states it.
const maxRowsPerUpsert = 200

// WriteStates upserts writes and metaWrites into the state table inside tx, in
// statements of at most maxRowsPerUpsert rows, so a transaction with any number
// of writes fits the database's parameter limit. A key keeps the column its
// transaction does not write: the metadata on a write of only the value, the value
// on a write of only the metadata. A delete clears both, even with a metadata write
// for the key. Nothing to write is not an
// error.
func (s *VaultStore) WriteStates(ctx context.Context, tx *sql.Tx, writes fstore.VaultWrites, metaWrites fstore.VaultMetaWrites) error {
	statements, err := s.upsertStates(writes, metaWrites)
	if err != nil {
		return errors.Wrap(err, "failed building upsert states query")
	}
	for _, st := range statements {
		logger.DebugfContext(ctx, "upserting %d rows into [%s]", len(st.params)/5, s.tables.StateTable)
		if _, err := tx.ExecContext(ctx, st.query, st.params...); err != nil {
			return errors.Wrap(err, "failed writing state")
		}
	}
	return nil
}

// stateRows are the rows of the state table a commit writes, by the columns their
// transactions wrote.
type stateRows struct {
	// both are rows whose value and metadata were written, and deletes, which drop the
	// metadata with the value.
	both []sqlbuild.Tuple
	// value are rows whose value only was written.
	value []sqlbuild.Tuple
	// metadata are rows whose metadata only was written.
	metadata []sqlbuild.Tuple
}

// The columns an upsert updates on a conflict, by the kind of its rows. A row updates only
// what its transaction wrote, as Fabric commits it (validation/tx_ops.go): writing only the
// value keeps the stored metadata, and writing only the metadata keeps the stored value.
const (
	setBoth     = "val = EXCLUDED.val, kversion = EXCLUDED.kversion, metadata = EXCLUDED.metadata"
	setValue    = "val = EXCLUDED.val, kversion = EXCLUDED.kversion"
	setMetadata = "kversion = EXCLUDED.kversion, metadata = EXCLUDED.metadata"
)

// upsertStatement is one upsert of the state table with its parameters.
type upsertStatement struct {
	query  string
	params []any
}

// upsertStates returns the upsert statements that write writes and metaWrites to the state
// table, at most maxRowsPerUpsert rows each, five parameters per row.
func (s *VaultStore) upsertStates(writes fstore.VaultWrites, metaWrites fstore.VaultMetaWrites) ([]upsertStatement, error) {
	rows, err := s.convertStateRows(writes, metaWrites)
	if err != nil {
		return nil, err
	}
	var statements []upsertStatement
	for _, kind := range []struct {
		rows []sqlbuild.Tuple
		set  string
	}{{rows.both, setBoth}, {rows.value, setValue}, {rows.metadata, setMetadata}} {
		for chunk := range slices.Chunk(kind.rows, maxRowsPerUpsert) {
			query, params := s.upsertStatesQuery(chunk, kind.set)
			statements = append(statements, upsertStatement{query: query, params: params})
		}
	}
	return statements, nil
}

// upsertStatesQuery builds the upsert statement for rows, which must not repeat
// an (ns, pkey), updating the columns of set on a conflict.
func (s *VaultStore) upsertStatesQuery(rows []sqlbuild.Tuple, set string) (string, []any) {
	return sqlbuild.NewWith(s.placeholder).
		WriteString("INSERT INTO " + s.tables.StateTable + " (ns,pkey,val,kversion,metadata) VALUES ").
		WriteTuples(rows).
		WriteString(" ON CONFLICT (ns,pkey) DO UPDATE SET " + set).
		Build()
}

// TxIDs returns the IDs of txs in order, leaving out the writes that belong to
// no transaction.
func TxIDs(txs []fstore.TxWrites) []driver.TxID {
	txIDs := make([]driver.TxID, 0, len(txs))
	for _, t := range txs {
		if t.TxID != "" {
			txIDs = append(txIDs, t.TxID)
		}
	}
	return txIDs
}

// PendingWrites merges, in order, the writes and metadata writes of the txs that
// are not Valid in tx, so a later transaction overwrites an earlier one on the
// same key. txIDs are the IDs of txs. Called after tx marked txIDs busy, the
// read cannot go stale before tx ends. The maps of txs are not modified.
func (s *VaultStore) PendingWrites(ctx context.Context, tx *sql.Tx, txs []fstore.TxWrites, txIDs []driver.TxID) (fstore.VaultWrites, fstore.VaultMetaWrites, error) {
	valid, err := s.validTxIDs(ctx, tx, txIDs)
	if err != nil {
		return nil, nil, err
	}

	writes := fstore.VaultWrites{}
	metaWrites := fstore.VaultMetaWrites{}
	for _, t := range txs {
		if valid[t.TxID] {
			continue
		}
		for ns, kv := range t.Writes {
			if writes[ns] == nil {
				writes[ns] = map[vstore.PKey]driver.VaultValue{}
			}
			maps.Copy(writes[ns], kv)
		}
		for ns, kv := range t.MetaWrites {
			if metaWrites[ns] == nil {
				metaWrites[ns] = map[vstore.PKey]fstore.VaultMetadataValue{}
			}
			maps.Copy(metaWrites[ns], kv)
		}
	}
	return writes, metaWrites, nil
}

// validTxIDs returns the transactions in txIDs whose status is Valid, read
// inside tx so the answer reflects the locks tx already holds.
func (s *VaultStore) validTxIDs(ctx context.Context, tx *sql.Tx, txIDs []driver.TxID) (map[driver.TxID]bool, error) {
	valid := map[driver.TxID]bool{}
	if len(txIDs) == 0 {
		return valid, nil
	}

	query, params := sqlbuild.NewWith(s.placeholder).
		WriteString("SELECT tx_id FROM " + s.tables.StatusTable).
		WriteWhere(sqlbuild.And(sqlbuild.In("tx_id", txIDs...), sqlbuild.Eq("code", fstore.TxStatusValid))).
		Build()

	rows, err := tx.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, errors.Wrap(err, "failed reading valid statuses")
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var txID driver.TxID
		if err := rows.Scan(&txID); err != nil {
			return nil, errors.Wrap(err, "failed scanning tx id")
		}
		valid[txID] = true
	}

	return valid, rows.Err()
}

// SetStatusesValid builds an UPDATE statement that marks all transactions in
// txIDs as Valid and clears their message, so a transaction committed after a
// local discard does not keep the discard reason. It returns the SQL query string
// and the corresponding argument slice ready for execution.
func (s *VaultStore) SetStatusesValid(txIDs []driver.TxID) (string, []any, error) {
	query, params := sqlbuild.NewWith(s.placeholder).
		WriteString("UPDATE " + s.tables.StatusTable + " SET message = '', code = ").
		WriteParam(fstore.TxStatusValid).
		WriteWhere(sqlbuild.In("tx_id", txIDs...)).
		Build()
	return query, params, nil
}

func (s *VaultStore) convertStateRows(writes fstore.VaultWrites, metaWrites fstore.VaultMetaWrites) (stateRows, error) {
	var rows stateRows
	for ns, write := range writes {
		metaWrite, ok := metaWrites[ns]
		if !ok {
			metaWrite = map[vstore.PKey]fstore.VaultMetadataValue{}
		}
		for pkey, val := range write {
			metadata := make([]byte, 0)
			var metaVersion driver.RawVersion
			var err error
			metaVal, withMetadata := metaWrite[pkey]
			if withMetadata {
				metadata, err = marshallMetadata(metaVal.Metadata)
				metaVersion = metaVal.Version
			}
			if len(metaVersion) > 0 && !bytes.Equal(val.Version, metaVersion) {
				logger.Warnf("different values passed for metadata version and data version: [%s] [%s]", metaVersion, val.Version)
			}
			if err != nil {
				return stateRows{}, errors.Wrapf(err, "failed to marshal metadata for [%s:%s]", ns, pkey)
			}
			row := sqlbuild.Tuple{ns, s.encodeKey(pkey), val.Raw, val.Version, metadata}
			switch {
			case len(val.Raw) == 0:
				// A delete drops the metadata with the value, even one the transaction writes.
				logger.Debugf("setting version of [%s] to nil", pkey)
				row[3] = driver.RawVersion(nil)
				row[4] = []byte{}
				rows.both = append(rows.both, row)
			case withMetadata:
				rows.both = append(rows.both, row)
			default:
				rows.value = append(rows.value, row)
			}
		}
	}

	for ns, metaWrite := range metaWrites {
		write, ok := writes[ns]
		if !ok {
			write = map[vstore.PKey]driver.VaultValue{}
		}
		for pkey, metaVal := range metaWrite {
			if _, ok = write[pkey]; ok {
				// MetaWrites already written in the previous section
				continue
			}
			metadata, err := marshallMetadata(metaVal.Metadata)
			if err != nil {
				return stateRows{}, errors.Wrapf(err, "failed to marshal metadata for [%s:%s]", ns, pkey)
			}
			rows.metadata = append(rows.metadata, sqlbuild.Tuple{ns, s.encodeKey(pkey), []byte{}, metaVal.Version, metadata})
		}
	}
	return rows, nil
}

type dbReader interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func newTxVaultReader(newVaultReader func() (*vaultReader, releaseFunc, error)) *txVaultReader {
	return &txVaultReader{newVaultReader: newVaultReader, release: func() error { return nil }}
}

type releaseFunc func() error

type txVaultReader struct {
	once           sync.Once
	newVaultReader func() (*vaultReader, releaseFunc, error)
	vr             *vaultReader
	release        releaseFunc
	// err holds the outcome of the single open attempt. It must live on the
	// struct rather than in setVaultReader: once.Do runs only once, so a local
	// would be nil on every later call and the caller would dereference a nil vr.
	// On failure vr and release keep their initial values, so Done stays safe.
	err error
}

func (r *txVaultReader) setVaultReader() error {
	r.once.Do(func() {
		vr, release, err := r.newVaultReader()
		if err != nil {
			r.err = err
			return
		}
		r.vr, r.release = vr, release
	})
	return r.err
}

func (r *txVaultReader) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*driver.VaultRead, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetState(ctx, namespace, key)
}

func (r *txVaultReader) GetStates(ctx context.Context, namespace vstore.Namespace, keys ...vstore.PKey) (fstore.TxStateIterator, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetStates(ctx, namespace, keys...)
}

func (r *txVaultReader) GetStateRange(ctx context.Context, namespace vstore.Namespace, kr vstore.KeyRange) (fstore.TxStateIterator, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetStateRange(ctx, namespace, kr)
}

func (r *txVaultReader) GetAllStates(ctx context.Context, namespace vstore.Namespace) (fstore.TxStateIterator, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetAllStates(ctx, namespace)
}

func (r *txVaultReader) GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, driver.RawVersion, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, nil, err
	}
	return r.vr.GetStateMetadata(ctx, namespace, key)
}

func (r *txVaultReader) GetLast(ctx context.Context) (*fstore.TxStatus, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetLast(ctx)
}

func (r *txVaultReader) GetTxStatus(ctx context.Context, txID driver.TxID) (*fstore.TxStatus, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetTxStatus(ctx, txID)
}

func (r *txVaultReader) GetTxStatuses(ctx context.Context, txIDs ...driver.TxID) (fstore.TxStatusIterator, error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetTxStatuses(ctx, txIDs...)
}

func (r *txVaultReader) GetAllTxStatuses(ctx context.Context, p vstore.Pagination) (*vstore.PageIterator[*fstore.TxStatus], error) {
	if err := r.setVaultReader(); err != nil {
		return nil, err
	}
	return r.vr.GetAllTxStatuses(ctx, p)
}

func (r *txVaultReader) Done() error {
	return r.release()
}

// vaultReader runs the vault's read queries. Errors from the database are
// returned through errorWrapper, so callers can match the backend-independent
// sentinels of the storage driver package.
type vaultReader struct {
	readDB       dbReader
	encodeKey    KeyEncoder
	tables       VaultTables
	errorWrapper vstore.SQLErrorWrapper
	timeout      vsqlstore.QueryTimeout
	placeholder  sqlbuild.Placeholder
}

// queryRows runs query on readDB and returns an iterator over its rows decoded by
// scan, which keeps the statement's deadline until it is closed.
func queryRows[V any](ctx context.Context, db *vaultReader, query string, params []any, scan func(*sql.Rows, *V) error) (iterators.Iterator[*V], error) {
	ctx, cancel := db.timeout.Context(ctx)
	rows, err := db.readDB.QueryContext(ctx, query, params...)
	if err != nil {
		cancel()
		return nil, db.errorWrapper.WrapError(err)
	}
	return vsqlstore.NewWrappedIteratorWithCancel(rows, func(v *V) error { return scan(rows, v) }, db.errorWrapper, cancel), nil
}

func scanVaultRead(rows *sql.Rows, r *driver.VaultRead) error {
	return rows.Scan(&r.Key, &r.Version, &r.Raw)
}

func (r *vaultReader) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*driver.VaultRead, error) {
	it, err := r.GetStates(ctx, namespace, key)
	if err != nil {
		return nil, err
	}
	return first(it)
}

func (r *vaultReader) GetStates(ctx context.Context, namespace vstore.Namespace, keys ...vstore.PKey) (fstore.TxStateIterator, error) {
	encoded := make([]any, len(keys))
	for i, k := range keys {
		encoded[i] = r.encodeKey(k)
	}
	return r.queryState(ctx, sqlbuild.And(sqlbuild.Eq("ns", namespace), sqlbuild.In("pkey", encoded...)))
}

func (r *vaultReader) GetStateRange(ctx context.Context, namespace vstore.Namespace, kr vstore.KeyRange) (fstore.TxStateIterator, error) {
	query, params := sqlbuild.NewWith(r.placeholder).
		WriteString("SELECT pkey, kversion, val FROM " + r.tables.StateTable).
		WriteWhere(sqlbuild.And(sqlbuild.Eq("ns", namespace), betweenKeys("pkey", kr.Start, kr.End, r.encodeKey))).
		WriteString(" ORDER BY pkey ASC").
		Build()

	logger.Debug(query, params)
	return queryRows(ctx, r, query, params, scanVaultRead)
}

func (r *vaultReader) GetAllStates(ctx context.Context, namespace vstore.Namespace) (fstore.TxStateIterator, error) {
	return r.queryState(ctx, sqlbuild.Eq("ns", namespace))
}

// betweenKeys returns a condition matching rows where col falls in the
// half-open range [start, end), with both bounds converted by encode. Empty
// start or end omits that bound; with both empty it renders the always-true
// (1=1), so every row matches.
func betweenKeys(col string, start, end vstore.PKey, encode KeyEncoder) sqlbuild.Condition {
	var parts []sqlbuild.Condition
	if start != "" {
		parts = append(parts, sqlbuild.Gte(col, encode(start)))
	}
	if end != "" {
		parts = append(parts, sqlbuild.Lt(col, encode(end)))
	}
	return sqlbuild.And(parts...)
}

// queryState runs a SELECT on the state table filtered by where and returns
// an iterator over the matching rows.
func (r *vaultReader) queryState(ctx context.Context, where sqlbuild.Condition) (fstore.TxStateIterator, error) {
	query, params := sqlbuild.NewWith(r.placeholder).
		WriteString("SELECT pkey, kversion, val FROM " + r.tables.StateTable).
		WriteWhere(where).
		Build()

	logger.Debug(query, params)
	return queryRows(ctx, r, query, params, scanVaultRead)
}

func (r *vaultReader) GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, driver.RawVersion, error) {
	query, params := sqlbuild.NewWith(r.placeholder).
		WriteString("SELECT metadata, kversion FROM " + r.tables.StateTable).
		WriteWhere(sqlbuild.And(sqlbuild.Eq("ns", namespace), sqlbuild.Eq("pkey", r.encodeKey(key)))).
		Build()
	logger.Debug(query, params)

	ctx, cancel := r.timeout.Context(ctx)
	defer cancel()
	row := r.readDB.QueryRowContext(ctx, query, params...)
	var m []byte
	var kversion driver.RawVersion
	err := row.Scan(&m, &kversion)
	if err != nil && errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errors.Wrap(r.errorWrapper.WrapError(err), "error querying db")
	}
	meta, err := unmarshalMetadata(m)
	if err != nil {
		return meta, nil, errors.Wrap(err, "error decoding metadata")
	}

	return meta, kversion, err
}

func (r *vaultReader) GetLast(ctx context.Context) (*fstore.TxStatus, error) {
	// Select the row with the highest pos that is not Busy
	it, err := r.queryStatus(ctx, sqlbuild.CondFunc(func(b *sqlbuild.Builder) {
		b.WriteString("pos=(SELECT max(pos) FROM " + r.tables.StatusTable + " WHERE code!=").
			WriteParam(fstore.TxStatusBusy).
			WriteString(")")
	}), vstore.NewNoPagination())
	if err != nil {
		return nil, err
	}
	return first(it)
}

func (r *vaultReader) GetTxStatus(ctx context.Context, txID driver.TxID) (*fstore.TxStatus, error) {
	it, err := r.queryStatus(ctx, sqlbuild.Eq("tx_id", txID), vstore.NewNoPagination())
	if err != nil {
		return nil, err
	}
	return first(it)
}

func (r *vaultReader) GetTxStatuses(ctx context.Context, txIDs ...driver.TxID) (fstore.TxStatusIterator, error) {
	if len(txIDs) == 0 {
		return iterators.Empty[*fstore.TxStatus](), nil
	}
	return r.queryStatus(ctx, sqlbuild.In("tx_id", txIDs...), vstore.NewNoPagination())
}

func (r *vaultReader) GetAllTxStatuses(ctx context.Context, p vstore.Pagination) (*vstore.PageIterator[*fstore.TxStatus], error) {
	if p == nil {
		return nil, errors.Errorf("invalid input pagination: %+v", p)
	}

	txStatusIterator, err := r.queryStatus(ctx, nil, p)
	if err != nil {
		return nil, err
	}
	return vstore.NewPageIterator[fstore.TxStatus](txStatusIterator, p)
}

// queryStatus runs a SELECT on the status table filtered by the optional
// where condition, applies pagination, and returns an iterator over the results.
func (r *vaultReader) queryStatus(ctx context.Context, where sqlbuild.Condition, p vstore.Pagination) (fstore.TxStatusIterator, error) {
	limit, offset, err := vstore.PageWindow(p)
	if err != nil {
		return nil, err
	}
	pag := sqlbuild.Paging{Limit: limit, Offset: offset}
	query, params := sqlbuild.NewWith(r.placeholder).
		WriteString("SELECT tx_id, code, message FROM " + r.tables.StatusTable).
		WriteWhere(where).
		WritePaging(pag).
		Build()
	logger.Debug(query, params)

	return queryRows(ctx, r, query, params, func(rows *sql.Rows, s *fstore.TxStatus) error { return rows.Scan(&s.TxID, &s.Code, &s.Message) })
}

func (s *VaultStore) Close() error {
	return errors.Join(s.writeDB.Close(), s.readDB.Close())
}

// Data marshal/unmarshal

// MetadataPageSize is the number of rows MetadataToProtobuf reads and rewrites at a time.
const MetadataPageSize = 1000

// ProtoMetadataTag is the first byte of every protobuf VaultMetadata the vault writes: the tag
// of field 1 (entries), length-delimited, which writers always set, even for an empty map. A gob
// stream starts with a message length, never this byte for a map, so the first byte tells the
// forms apart without depending on the type ids gob assigned earlier in the process.
const ProtoMetadataTag = 0x0a

// marshallMetadata encodes metadata as a deterministic protobuf VaultMetadata, the form
// toProtoMetadata gives. It refuses a key that is not valid UTF-8, which protobuf cannot carry;
// no committed transaction holds one, as the rwset carries metadata keys as protobuf strings too.
func marshallMetadata(metadata map[string][]byte) ([]byte, error) {
	for k := range metadata {
		if !utf8.ValidString(k) {
			return nil, errors.Errorf("metadata key [%q] is not valid UTF-8", k)
		}
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(&fabricpb.VaultMetadata{Entries: &fabricpb.Entries{Values: metadata}})
}

// toProtoMetadata returns the deterministic protobuf VaultMetadata of m if it decodes back to
// the entries of m (see sameMetadata), so that no metadata is replaced by protobuf that reads
// differently. The entries are always set, so an empty or nil map encodes as 0a 00 and reads
// back as an empty map, as its gob encoding does, not as no metadata.
func toProtoMetadata(m map[string][]byte) ([]byte, bool) {
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(&fabricpb.VaultMetadata{Entries: &fabricpb.Entries{Values: m}})
	if err != nil {
		return nil, false
	}
	back, err := unmarshalMetadata(raw)
	if err != nil || !sameMetadata(m, back) {
		return nil, false
	}
	return raw, true
}

// sameMetadata reports whether a and b hold the same keys with the same bytes. A nil value
// equals an empty one, as gob decodes an empty value as nil and protobuf as empty.
func sameMetadata(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !bytes.Equal(av, bv) {
			return false
		}
	}
	return true
}

// unmarshalMetadata decodes metadata in either form the vault stores: input starting with
// ProtoMetadataTag is protobuf VaultMetadata, other input is gob. Empty input is no metadata
// and returns a nil map; protobuf metadata returns a non-nil map, empty for no entries.
func unmarshalMetadata(input []byte) (map[string][]byte, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if input[0] == ProtoMetadataTag { //nolint:gosec // G602: input is not empty, checked above
		var m fabricpb.VaultMetadata
		if err := proto.Unmarshal(input, &m); err != nil {
			return nil, err
		}
		if values := m.GetEntries().GetValues(); values != nil {
			return values, nil
		}
		return map[string][]byte{}, nil
	}
	var m map[string][]byte
	err := gob.NewDecoder(bytes.NewReader(input)).Decode(&m)
	return m, err
}

// metadataRow is a row of the state table with metadata. pkey keeps the type the driver
// scanned, so that it binds back as the same SQL type: TEXT on SQLite, BYTEA on Postgres.
type metadataRow struct {
	ns       string
	pkey     any
	metadata []byte
}

// MetadataToProtobuf is the vault's contract step 2 on both dialects. It rewrites the gob
// metadata of every row as the protobuf toProtoMetadata gives, in pages of MetadataPageSize
// rows in (ns, pkey) order. Each page is read in full and its rows closed before its rows are
// updated, as a connection runs one statement at a time. Rows without metadata and rows
// already in protobuf stay unchanged; rows that do not decode as gob or do not convert exactly
// stay unchanged too and are counted in one warning. A row is rewritten only if its metadata
// still holds the bytes the step read: on Postgres the step runs in READ COMMITTED and does not
// lock the state table, so a node that keeps running can commit new metadata for a row after
// the step read it. Such a row keeps the metadata that node wrote, which readers accept in
// either form, and is counted separately.
func (s *VaultStore) MetadataToProtobuf(ctx context.Context, q migrate.Execer) error {
	table := s.tables.StateTable
	read, converted, changed, failed := 0, 0, 0, 0
	// The first page has no lower bound, so that a row with the empty key is read too.
	query, args := "SELECT ns, pkey, metadata FROM "+table+" WHERE length(metadata) > 0 ORDER BY ns, pkey LIMIT $1", []any{MetadataPageSize} //nolint:gosec // table name comes from configuration
	for {
		page, err := readMetadataPage(ctx, q, query, args...)
		if err != nil {
			return errors.Wrapf(err, "failed reading [%s]", table)
		}
		for _, r := range page {
			if r.metadata[0] == ProtoMetadataTag {
				continue
			}
			m, err := unmarshalMetadata(r.metadata)
			if err != nil {
				failed++
				continue
			}
			raw, ok := toProtoMetadata(m)
			if !ok {
				failed++
				continue
			}
			res, err := q.ExecContext(ctx, "UPDATE "+table+" SET metadata = $1 WHERE ns = $2 AND pkey = $3 AND metadata = $4", raw, r.ns, r.pkey, r.metadata) //nolint:gosec // table name comes from configuration
			if err != nil {
				return errors.Wrapf(err, "failed rewriting metadata of [%s:%v] in [%s]", r.ns, r.pkey, table)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return errors.Wrapf(err, "failed rewriting metadata of [%s:%v] in [%s]", r.ns, r.pkey, table)
			}
			if n == 0 {
				changed++
				continue
			}
			converted++
		}
		read += len(page)
		logger.Infof("store [%s]: read %d row(s) with metadata, rewrote %d as protobuf, %d changed meanwhile and left as is, so far", table, read, converted, changed)
		if len(page) < MetadataPageSize {
			break
		}
		last := page[len(page)-1]
		query, args = "SELECT ns, pkey, metadata FROM "+table+" WHERE (ns, pkey) > ($1, $2) AND length(metadata) > 0 ORDER BY ns, pkey LIMIT $3", []any{last.ns, last.pkey, MetadataPageSize} //nolint:gosec // table name comes from configuration
	}
	if failed > 0 {
		logger.Warnf("store [%s]: %d row(s) of metadata do not convert to protobuf and stay gob", table, failed)
	}
	logger.Infof("store [%s]: rewrote the metadata of %d row(s) as protobuf; %d row(s) changed meanwhile and were left as is", table, converted, changed)
	return nil
}

// readMetadataPage runs query and returns all its rows, closed.
func readMetadataPage(ctx context.Context, q migrate.Execer, query string, args ...any) ([]metadataRow, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var page []metadataRow
	for rows.Next() {
		var r metadataRow
		if err := rows.Scan(&r.ns, &r.pkey, &r.metadata); err != nil {
			return nil, err
		}
		page = append(page, r)
	}
	return page, rows.Err()
}

// first returns the first element of it, or nil when it is empty, and closes it.
func first[T any](it iterators.Iterator[*T]) (*T, error) {
	defer it.Close()
	return it.Next()
}
