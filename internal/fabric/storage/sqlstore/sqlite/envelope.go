/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type EnvelopeStore struct {
	*sqlstore.EnvelopeStore
}

func NewEnvelopeStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*EnvelopeStore, error) {
	name, err := table("env")
	if err != nil {
		return nil, err
	}
	return buildEnvelopeStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, vsqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEnvelopeStore(readDB *sql.DB, writeDB vsqlstore.WriteDB, table string, timeout vsqlstore.QueryTimeout) *EnvelopeStore {
	return &EnvelopeStore{EnvelopeStore: sqlstore.NewEnvelopeStore(writeDB, readDB, table, &isqlite.ErrorMapper{}, timeout)}
}
