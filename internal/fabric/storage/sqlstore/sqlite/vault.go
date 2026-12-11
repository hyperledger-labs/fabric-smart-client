/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/deadline"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

type VaultStore struct {
	*sqlstore.VaultStore

	tables  sqlstore.VaultTables
	readDB  *sql.DB
	writeDB vsqlstore.WriteDB
}

func NewVaultStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*VaultStore, error) {
	tables, err := sqlstore.NewVaultTables(table)
	if err != nil {
		return nil, err
	}
	return buildVaultStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), tables, vsqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildVaultStore(readDB *sql.DB, writeDB vsqlstore.WriteDB, tables sqlstore.VaultTables, timeout vsqlstore.QueryTimeout) *VaultStore {
	return &VaultStore{
		VaultStore: sqlstore.NewVaultStore(writeDB, readDB, tables, &isqlite.ErrorMapper{}, encodeKey, isqlite.IsolationLevels, timeout, isqlstore.QuestionPlaceholder),
		tables:     tables,
		readDB:     readDB,
		writeDB:    writeDB,
	}
}

// encodeKey binds keys as TEXT. SQLite stores TEXT with its length, so U+0000
// survives, and its default BINARY collation compares keys bytewise.
func encodeKey(k vstore.PKey) any { return k }

// Store marks the transactions of txs busy, upserts the writes of those not
// already Valid, and marks them all valid, in one database transaction bounded
// as a whole by the store's query timeout. The writes go in statements of a
// bounded number of rows (see fsqlstore.VaultStore.WriteStates), so their number
// is not limited by SQLite's parameter limit. Database errors are mapped by
// isqlite.ErrorMapper.
func (s *VaultStore) Store(ctx context.Context, txs ...driver.TxWrites) error {
	if len(txs) == 0 {
		logger.DebugfContext(ctx, "Nothing to write")
		return nil
	}
	return (&isqlite.ErrorMapper{}).WrapError(s.storeTx(ctx, txs))
}

func (s *VaultStore) storeTx(ctx context.Context, txs []driver.TxWrites) (err error) {
	s.GlobalLock.RLock()
	defer s.GlobalLock.RUnlock()

	ctx, cancel := s.Timeout.Context(ctx)
	defer cancel()
	// Deferred after cancel, so it runs first and sees only the expiry.
	defer func() { err = deadline.Join(ctx, err) }()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "failed to initiate db transaction")
	}
	defer func() { _ = tx.Rollback() }()

	txIDs := sqlstore.TxIDs(txs)

	if len(txIDs) > 0 {
		query, params, err := s.SetStatusesBusy(txIDs)
		if err != nil {
			return errors.Wrap(err, "failed building busy query")
		}
		logger.Debug(query, txIDs)
		if _, err := tx.ExecContext(ctx, query, params...); err != nil {
			return errors.Wrap(err, "failed setting tx to busy")
		}
	}

	// The busy upsert took the write lock, so no other replica can commit one of
	// txIDs before this transaction ends. A replica sharing the file may already
	// have committed some, and later transactions on top of them: writing theirs
	// again would roll those keys back.
	writes, metaWrites, err := s.PendingWrites(ctx, tx, txs, txIDs)
	if err != nil {
		return err
	}

	if err := s.WriteStates(ctx, tx, writes, metaWrites); err != nil {
		return err
	}

	if len(txIDs) > 0 {
		query, params, err := s.SetStatusesValid(txIDs)
		if err != nil {
			return errors.Wrap(err, "failed building valid query")
		}
		logger.Debug(query, txIDs)
		if _, err := tx.ExecContext(ctx, query, params...); err != nil {
			return errors.Wrap(err, "failed setting tx to valid")
		}
	}

	return tx.Commit()
}

// stateColumns declares the state table's columns without the primary key, for
// the staging table of a primary-key reorder.
const stateColumns = "ns TEXT NOT NULL, pkey TEXT NOT NULL, val BYTEA DEFAULT '', kversion BYTEA DEFAULT '', metadata BYTEA DEFAULT ''"

// CreateSchema creates the status and state tables if they do not exist. The
// state table's primary key is (ns, pkey). A table whose primary key is
// (pkey, ns) is rebuilt in one transaction, copying every row. The key order
// is read once before that transaction, so an upgraded table is left alone,
// and again after a write lock, so replicas sharing the file rebuild it once.
func (s *VaultStore) CreateSchema(ctx context.Context) error {
	if err := vsqlstore.InitSchema(ctx, s.writeDB, s.schema()); err != nil {
		return err
	}
	return isqlite.ReorderPrimaryKey(ctx, s.readDB, s.writeDB, s.tables.StateTable, stateColumns, "ns, pkey, val, kversion, metadata")
}

// StoreName returns the state table name; it identifies the vault in the
// versions table.
func (s *VaultStore) StoreName() string { return s.tables.StateTable }

// Steps returns the vault's schema steps. Step 1 creates the status and state
// tables if they do not exist and rebuilds a state table keyed (pkey, ns).
// Step 2, a required contract step, rewrites gob metadata as protobuf (see
// fsqlstore.VaultStore.MetadataToProtobuf); binaries that read only gob refuse the
// vault afterwards, and this binary refuses it before.
func (s *VaultStore) Steps() []migrate.Step {
	return []migrate.Step{{
		Version: 1,
		Name:    "create tables",
		SQL:     []string{s.schema()},
		Go: func(ctx context.Context, q migrate.Execer) error {
			return isqlite.ReorderPrimaryKeyTx(ctx, q, s.tables.StateTable, stateColumns, "ns, pkey, val, kversion, metadata")
		},
	}, {
		Version:  2,
		Name:     "metadata as protobuf",
		Go:       s.MetadataToProtobuf,
		Contract: true,
		Required: true,
	}}
}

func (s *VaultStore) schema() string {
	return fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		pos INTEGER PRIMARY KEY,
		tx_id TEXT UNIQUE NOT NULL,
		code INT NOT NULL DEFAULT (%d),
		message TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS tx_id_%s ON %s ( tx_id );

	CREATE TABLE IF NOT EXISTS %s (
		ns TEXT NOT NULL,
		pkey TEXT NOT NULL,
		val BYTEA DEFAULT '',
		kversion BYTEA DEFAULT '',
		metadata BYTEA DEFAULT '',
		PRIMARY KEY (ns, pkey)
	);`, s.tables.StatusTable,
		driver.TxStatusUnknown,
		s.tables.StatusTable, s.tables.StatusTable,
		s.tables.StateTable)
}
