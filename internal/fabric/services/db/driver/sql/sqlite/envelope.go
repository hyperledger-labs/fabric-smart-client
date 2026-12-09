/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type EnvelopeStore struct {
	*common.EnvelopeStore
}

func NewEnvelopeStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*EnvelopeStore, error) {
	name, err := table("env")
	if err != nil {
		return nil, err
	}
	return buildEnvelopeStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEnvelopeStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *EnvelopeStore {
	return &EnvelopeStore{EnvelopeStore: common.NewEnvelopeStore(writeDB, readDB, table, &isqlite.ErrorMapper{}, timeout)}
}
