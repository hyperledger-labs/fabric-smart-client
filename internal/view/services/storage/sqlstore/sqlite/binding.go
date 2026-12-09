/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type BindingStore struct {
	*isqlstore.BindingStore
	table        string
	writeDB      sqlstore.WriteDB
	errorWrapper driver.SQLErrorWrapper
}

func NewBindingStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*BindingStore, error) {
	name, err := table("bind")
	if err != nil {
		return nil, err
	}
	return buildBindingStore(dbs.ReadDB, NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildBindingStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *BindingStore {
	errorWrapper := &ErrorMapper{}
	return &BindingStore{
		BindingStore: isqlstore.NewBindingStore(readDB, writeDB, table, errorWrapper, timeout, isqlstore.QuestionPlaceholder),
		table:        table,
		writeDB:      writeDB,
		errorWrapper: errorWrapper,
	}
}
