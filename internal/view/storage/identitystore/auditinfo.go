/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identitystore

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// NewAuditInfoStore returns an audit-info store over table, reading through
// readDB and writing through writeDB. Its queries use $N placeholders, which
// both SQLite and Postgres accept. timeout bounds each statement.
func NewAuditInfoStore(writeDB sqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout sqlstore.QueryTimeout) *AuditInfoStore {
	return &AuditInfoStore{
		table:        table,
		errorWrapper: errorWrapper,
		readDB:       readDB,
		writeDB:      writeDB,
		timeout:      timeout,
	}
}

// AuditInfoStore is a write-once store of the audit info of identities.
type AuditInfoStore struct {
	table        string
	errorWrapper driver.SQLErrorWrapper
	readDB       *sql.DB
	writeDB      sqlstore.WriteDB
	timeout      sqlstore.QueryTimeout
}

// GetAuditInfo returns the audit info of id, or nil when there is none.
func (db *AuditInfoStore) GetAuditInfo(ctx context.Context, id view.Identity) ([]byte, error) {
	query, params := sqlbuild.New().
		WriteString("SELECT audit_info FROM " + db.table).
		WriteWhere(sqlbuild.Eq("id", id.UniqueID())).
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	info, err := sqlstore.QueryUniqueContext[[]byte](ctx, db.readDB, query, params...)
	return info, db.errorWrapper.WrapError(err)
}

// PutAuditInfo stores info as the audit info of id. If id already has audit
// info, it keeps the stored value and returns nil when that value equals info,
// or an error wrapping [driver.ErrConflict] when it differs. It reads the
// stored value back after the insert, which is safe because the store never
// updates or deletes a row.
func (db *AuditInfoStore) PutAuditInfo(ctx context.Context, id view.Identity, info []byte) error {
	query, params := sqlbuild.New().
		WriteString("INSERT INTO " + db.table + " (id,audit_info) VALUES ").
		WriteTuples([]sqlbuild.Tuple{{id.UniqueID(), info}}).
		WriteString(" ON CONFLICT DO NOTHING").
		Build()

	logger.Debug(query, params)
	inserted, err := execInsert(ctx, db.writeDB, db.timeout, db.errorWrapper, query, params...)
	if err != nil || inserted {
		return err
	}
	stored, err := db.GetAuditInfo(ctx, id)
	if err != nil {
		return errors.WithMessagef(err, "failed reading stored audit info of [%s]", id)
	}
	return checkStored(id.UniqueID(), stored, info)
}

func (db *AuditInfoStore) CreateSchema(ctx context.Context) error {
	return sqlstore.InitSchema(ctx, db.writeDB, db.schema())
}

// StoreName returns the table name; it identifies the store in the versions table.
func (db *AuditInfoStore) StoreName() string { return db.table }

// Steps returns the store's schema steps. Step 1 creates the table if it does not exist.
func (db *AuditInfoStore) Steps() []migrate.Step {
	return []migrate.Step{{Version: 1, Name: "create table", SQL: []string{db.schema()}}}
}

func (db *AuditInfoStore) schema() string {
	return fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		id TEXT NOT NULL PRIMARY KEY,
		audit_info BYTEA NOT NULL
	);`, db.table)
}

// execInsert and checkStored are copies of the ones of isqlstore.SimpleKeyDataStore, the
// other store that writes a value once and then only checks it.
func execInsert(ctx context.Context, writeDB sqlstore.WriteDB, timeout sqlstore.QueryTimeout, errorWrapper driver.SQLErrorWrapper, query string, params ...any) (bool, error) {
	ctx, cancel := timeout.Context(ctx)
	defer cancel()
	result, err := writeDB.ExecContext(ctx, query, params...)
	if err != nil {
		return false, errors.Wrapf(errorWrapper.WrapError(err), "failed executing query [%s]", query)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false, errors.Wrapf(errorWrapper.WrapError(err), "failed reading affected rows of query [%s]", query)
	}
	return rowsAffected > 0, nil
}

func checkStored(key string, stored, data []byte) error {
	if bytes.Equal(stored, data) {
		return nil
	}
	return errors.Wrapf(driver.ErrConflict, "key [%s] already holds a different value", key)
}

var logger = logging.MustGetLogger()
