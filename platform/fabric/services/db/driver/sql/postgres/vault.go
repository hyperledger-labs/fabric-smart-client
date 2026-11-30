/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/deadline"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	fsqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/db/driver/sql/common"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common/migrate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres"
)

type VaultStore struct {
	*fsqlcommon.VaultStore

	tables  fsqlcommon.VaultTables
	writeDB *sql.DB
}

// NewVaultStore creates a postgres-backed VaultStore for the given
// read/write database and table names.
func NewVaultStore(dbs *drivercommon.RWDB, tables fsqlcommon.TableNames) (*VaultStore, error) {
	return buildVaultStore(dbs.ReadDB, dbs.WriteDB, fsqlcommon.VaultTables{
		StateTable:  tables.State,
		StatusTable: tables.Status,
	}, common.QueryTimeout(dbs.QueryTimeout)), nil
}

// buildVaultStore is the internal constructor.
func buildVaultStore(readDB, writeDB *sql.DB, tables fsqlcommon.VaultTables, timeout common.QueryTimeout) *VaultStore {
	return &VaultStore{
		VaultStore: fsqlcommon.NewVaultStore(writeDB, readDB, tables, &postgres.ErrorMapper{}, encodeKey, postgres.IsolationLevels, timeout),
		tables:     tables,
		writeDB:    writeDB,
	}
}

// encodeKey binds keys as BYTEA. Postgres TEXT rejects U+0000, which every
// composite key contains, and orders by the database collation; BYTEA stores any
// key verbatim and compares bytewise, as Fabric orders keys.
func encodeKey(k driver.PKey) any { return []byte(k) }

// Store marks the transactions of txs busy, upserts the writes of those not
// already Valid, and marks them all valid, in one database transaction. Storing
// the same transactions again finds them Valid and leaves the rows as they are;
// this makes a retry safe after a connection lost during COMMIT, when the outcome
// is unknown. The query timeout bounds the transaction as a whole, COMMIT
// included; when it expires, the error wraps context.DeadlineExceeded, also
// when pgx reports the connection it closed. Database errors are mapped by
// postgres.ErrorMapper.
func (db *VaultStore) Store(ctx context.Context, txs ...driver.TxWrites) error {
	return (&postgres.ErrorMapper{}).WrapError(db.storeTx(ctx, txs))
}

func (db *VaultStore) storeTx(ctx context.Context, txs []driver.TxWrites) (err error) {
	db.GlobalLock.RLock()
	defer db.GlobalLock.RUnlock()

	ctx, cancel := db.Timeout.Context(ctx)
	defer cancel()
	// Deferred after cancel, so it runs first and sees only the expiry.
	defer func() { err = deadline.Join(ctx, err) }()
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "failed to initiate db transaction")
	}
	defer func() { _ = tx.Rollback() }()

	txIDs := fsqlcommon.TxIDs(txs)

	if len(txIDs) > 0 {
		query, params, err := db.SetStatusesBusy(txIDs)
		if err != nil {
			return errors.Wrap(err, "failed building busy query")
		}
		logger.Debug(query, len(params), params)
		if _, err := tx.ExecContext(ctx, query, params...); err != nil {
			return errors.Wrap(err, "failed setting tx to busy")
		}
	}

	// The busy upsert locked the status row of every transaction in txIDs, the
	// Valid ones included, so no other replica can commit one of them before this
	// transaction ends. A replica sharing the database may already have committed
	// some, and later transactions on top of them: writing theirs again would
	// roll those keys back.
	writes, metaWrites, err := db.PendingWrites(ctx, tx, txs, txIDs)
	if err != nil {
		return err
	}

	if len(writes) > 0 || len(metaWrites) > 0 {
		query, params, err := db.UpsertStates(writes, metaWrites)
		if err != nil {
			return errors.Wrap(err, "failed building upsert states query")
		}
		logger.Debug(query, len(params), params)
		if _, err := tx.ExecContext(ctx, query, params...); err != nil {
			return errors.Wrap(err, "failed writing state")
		}
	}
	if len(txIDs) > 0 {
		query, params, err := db.SetStatusesValid(txIDs)
		if err != nil {
			return errors.Wrap(err, "failed building valid query")
		}
		logger.Debug(query, len(params), params)
		if _, err := tx.ExecContext(ctx, query, params...); err != nil {
			return errors.Wrap(err, "failed setting tx to valid")
		}
	}

	return tx.Commit()
}

// CreateSchema creates the status and state tables if they do not exist. The
// state table's primary key is (ns, pkey). An existing table is then brought to
// that layout: pkey is converted from TEXT to BYTEA when needed (see
// convertTextKeysTx), and a primary key of (pkey, ns) is reordered to (ns, pkey).
// Each change reads the layout once without a lock, so an upgraded table never
// blocks, and again under ACCESS EXCLUSIVE, so replicas sharing the database
// perform each change once.
func (db *VaultStore) CreateSchema() error {
	if err := common.InitSchema(db.writeDB, db.schema()); err != nil {
		return err
	}
	if err := db.inTx(context.Background(), db.convertTextKeysTx); err != nil {
		return err
	}
	return postgres.ReorderPrimaryKey(db.writeDB, db.tables.StateTable)
}

// StoreName returns the state table name; it identifies the vault in the
// versions table.
func (db *VaultStore) StoreName() string { return db.tables.StateTable }

// Steps returns the vault's schema steps. Step 1 creates the status and state
// tables if they do not exist, converts a TEXT pkey to BYTEA and reorders a
// primary key of (pkey, ns) to (ns, pkey). Step 2, a required contract step,
// rewrites gob metadata as protobuf (see fsqlcommon.VaultStore.MetadataToProtobuf);
// binaries that read only gob refuse the vault afterwards, and this binary refuses
// it before.
func (db *VaultStore) Steps() []migrate.Step {
	return []migrate.Step{{
		Version: 1,
		Name:    "create tables",
		SQL:     []string{db.schema()},
		Go: func(ctx context.Context, q migrate.Execer) error {
			if err := db.convertTextKeysTx(ctx, q); err != nil {
				return err
			}
			return postgres.ReorderPrimaryKeyTx(ctx, q, db.tables.StateTable)
		},
	}, {
		Version:  2,
		Name:     "metadata as protobuf",
		Go:       db.MetadataToProtobuf,
		Contract: true,
		Required: true,
	}}
}

func (db *VaultStore) schema() string {
	return fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		pos SERIAL PRIMARY KEY,
		tx_id TEXT UNIQUE NOT NULL,
		code INT NOT NULL DEFAULT (%d),
		message TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS tx_id_%s ON %s ( tx_id );

	CREATE TABLE IF NOT EXISTS %s (
		ns TEXT NOT NULL,
		pkey BYTEA NOT NULL,
		val BYTEA,
		kversion BYTEA,
		metadata BYTEA,
		PRIMARY KEY (ns, pkey)
	);`, db.tables.StatusTable,
		driver.Unknown,
		db.tables.StatusTable, db.tables.StatusTable,
		db.tables.StateTable)
}

// inTx runs f in one transaction on the write pool.
func (db *VaultStore) inTx(ctx context.Context, f func(context.Context, migrate.Execer) error) error {
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrap(err, "failed to initiate db transaction")
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// convertTextKeysTx converts a state table whose pkey column is TEXT to BYTEA
// in place, inside the caller's transaction q. A TEXT pkey column holds keys in
// an escaped form, U+0000 as "?0?" and U+10FFFF as "?1?", which keys bound by
// encodeKey would never match. The conversion maps both sequences back to their
// UTF-8 bytes, so every key reads back as it did through the escaped form. A
// literal "?0?" or "?1?" in a key is indistinguishable from an escape and is
// converted too; where the two overlap, as in "?0?1?", "?0?" is converted
// first.
//
// It reads the column type without a lock, so a BYTEA table is never locked;
// otherwise it locks the table in ACCESS EXCLUSIVE mode and reads the type
// again, so a node converting the same table at the same time waits and then
// finds a BYTEA column. Any pkey type other than TEXT or BYTEA is an error.
func (db *VaultStore) convertTextKeysTx(ctx context.Context, q migrate.Execer) error {
	if t, err := db.pkeyType(ctx, q); err != nil || t == "bytea" {
		return err
	}
	if _, err := q.ExecContext(ctx, "LOCK TABLE "+db.tables.StateTable+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		return errors.Wrapf(err, "failed locking state table [%s]", db.tables.StateTable)
	}
	pkeyType, err := db.pkeyType(ctx, q)
	if err != nil {
		return err
	}
	switch pkeyType {
	case "bytea":
		return nil
	case "text":
		logger.Infof("converting pkey of state table [%s] from text to bytea", db.tables.StateTable)
		// The replacements run on the hex form, since Postgres has no bytea
		// replace. A match cannot straddle a byte boundary: that would need the
		// byte 0xF3 followed by 0x03 or 0x13, which is not valid UTF-8.
		if _, err := q.ExecContext(ctx, "ALTER TABLE "+db.tables.StateTable+` ALTER COLUMN pkey TYPE BYTEA USING
			decode(replace(replace(encode(convert_to(pkey, 'UTF8'), 'hex'), '3f303f', '00'), '3f313f', 'f48fbfbf'), 'hex')`); err != nil {
			return errors.Wrapf(err, "failed converting pkey of state table [%s] to bytea", db.tables.StateTable)
		}
		return nil
	default:
		return errors.Errorf("state table [%s] stores pkey as [%s], expected [bytea]", db.tables.StateTable, pkeyType)
	}
}

// pkeyType returns the SQL type of the state table's pkey column.
func (db *VaultStore) pkeyType(ctx context.Context, q migrate.Execer) (string, error) {
	var t string
	if err := q.QueryRowContext(ctx,
		"SELECT format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'pkey'",
		db.tables.StateTable,
	).Scan(&t); err != nil {
		return "", errors.Wrapf(err, "failed reading pkey type of state table [%s]", db.tables.StateTable)
	}
	return t, nil
}
