/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type SignerInfoStore struct {
	*isqlstore.SignerInfoStore
}

func NewSignerInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*SignerInfoStore, error) {
	name, err := table("sign")
	if err != nil {
		return nil, err
	}
	return buildSignerInfoStore(dbs.ReadDB, NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildSignerInfoStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *SignerInfoStore {
	return &SignerInfoStore{SignerInfoStore: isqlstore.NewSignerInfoStore(writeDB, readDB, table, &ErrorMapper{}, timeout, isqlstore.QuestionPlaceholder)}
}
