/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package identitystore

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// NewSignerInfoStore returns a signer-info store over table, reading through
// readDB and writing through writeDB. Its queries write their parameters in
// style placeholder, which the database must bind. timeout bounds each
// statement.
func NewSignerInfoStore(writeDB sqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout sqlstore.QueryTimeout, placeholder sqlstore.Placeholder) *SignerInfoStore {
	return &SignerInfoStore{
		table:        table,
		errorWrapper: errorWrapper,
		readDB:       readDB,
		writeDB:      writeDB,
		timeout:      timeout,
		placeholder:  placeholder,
	}
}

type SignerInfoStore struct {
	table        string
	errorWrapper driver.SQLErrorWrapper
	readDB       *sql.DB
	writeDB      sqlstore.WriteDB
	timeout      sqlstore.QueryTimeout
	placeholder  sqlstore.Placeholder
}

func (db *SignerInfoStore) FilterExistingSigners(ctx context.Context, ids ...view.Identity) ([]view.Identity, error) {
	idHashes := make([]string, len(ids))
	inverseMap := make(map[string]view.Identity, len(ids))
	for i, id := range ids {
		idHash := id.UniqueID()
		idHashes[i] = idHash
		inverseMap[idHash] = id
	}

	query, params := isqlstore.NewBuilder(db.placeholder).
		WriteString("SELECT id FROM " + db.table).
		WriteWhere(sqlbuild.In("id", idHashes...)).
		Build()
	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	rows, err := db.readDB.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, errors.Wrap(err, "error querying db")
	}
	defer func() { _ = rows.Close() }()

	existingSigners := make([]view.Identity, 0)
	for rows.Next() {
		var idHash string
		if err := rows.Scan(&idHash); err != nil {
			return nil, errors.Wrap(err, "failed scanning row")
		}
		existingSigners = append(existingSigners, inverseMap[idHash])
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "error iterating rows")
	}
	logger.DebugfContext(ctx, "Found %d out of %d signers", len(existingSigners), len(ids))
	return existingSigners, nil
}

func (db *SignerInfoStore) PutSigner(ctx context.Context, id view.Identity) error {
	query, params := isqlstore.NewBuilder(db.placeholder).
		WriteString("INSERT INTO " + db.table + " (id) VALUES ").
		WriteTuples([]sqlbuild.Tuple{{id.UniqueID()}}).
		Build()

	logger.Debug(query, params)
	ctx, cancel := db.timeout.Context(ctx)
	defer cancel()
	_, execErr := db.writeDB.ExecContext(ctx, query, params...)
	if execErr == nil {
		logger.DebugfContext(ctx, "signer [%s] registered", id)

		return nil
	}
	err := db.errorWrapper.WrapError(execErr)
	if errors.Is(err, driver.ErrUniqueKeyViolation) {
		logger.InfofContext(ctx, "signer [%s] already in db. Skipping...", id)

		return nil
	}

	return errors.Wrapf(err, "failed executing query [%s]", query)
}

func (db *SignerInfoStore) CreateSchema(ctx context.Context) error {
	return sqlstore.InitSchema(ctx, db.writeDB, db.schema())
}

// StoreName returns the table name; it identifies the store in the versions table.
func (db *SignerInfoStore) StoreName() string { return db.table }

// Steps returns the store's schema steps. Step 1 creates the table if it does not exist.
func (db *SignerInfoStore) Steps() []migrate.Step {
	return []migrate.Step{{Version: 1, Name: "create table", SQL: []string{db.schema()}}}
}

func (db *SignerInfoStore) schema() string {
	return fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS %s (
		id TEXT NOT NULL PRIMARY KEY
	);`, db.table)
}
