/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type EndorseTxStore struct {
	*common.EndorseTxStore
}

func NewEndorseTxStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*EndorseTxStore, error) {
	name, err := table("etx")
	if err != nil {
		return nil, err
	}
	return buildEndorseTxStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEndorseTxStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *EndorseTxStore {
	return &EndorseTxStore{EndorseTxStore: common.NewEndorseTxStore(writeDB, readDB, table, &ipostgres.ErrorMapper{}, timeout)}
}
