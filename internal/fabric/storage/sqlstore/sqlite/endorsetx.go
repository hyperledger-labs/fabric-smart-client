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

type EndorseTxStore struct {
	*sqlstore.EndorseTxStore
}

func NewEndorseTxStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*EndorseTxStore, error) {
	name, err := table("etx")
	if err != nil {
		return nil, err
	}
	return buildEndorseTxStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, vsqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEndorseTxStore(readDB *sql.DB, writeDB vsqlstore.WriteDB, table string, timeout vsqlstore.QueryTimeout) *EndorseTxStore {
	return &EndorseTxStore{EndorseTxStore: sqlstore.NewEndorseTxStore(writeDB, readDB, table, &isqlite.ErrorMapper{}, timeout)}
}
