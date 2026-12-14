/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type SignerInfoStore struct {
	*identitystore.SignerInfoStore
}

func NewSignerInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*SignerInfoStore, error) {
	name, err := table("sign")
	if err != nil {
		return nil, err
	}
	return buildSignerInfoStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildSignerInfoStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *SignerInfoStore {
	return &SignerInfoStore{SignerInfoStore: identitystore.NewSignerInfoStore(writeDB, readDB, table, &isqlite.ErrorMapper{}, timeout, sqlbuild.Question)}
}
