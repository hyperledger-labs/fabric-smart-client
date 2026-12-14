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
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type BindingStore struct {
	*identitystore.BindingStore
	table        string
	writeDB      sqlstore.WriteDB
	errorWrapper driver.SQLErrorWrapper
}

func NewBindingStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*BindingStore, error) {
	name, err := table("bind")
	if err != nil {
		return nil, err
	}
	return buildBindingStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildBindingStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *BindingStore {
	errorWrapper := &isqlite.ErrorMapper{}
	return &BindingStore{
		BindingStore: identitystore.NewBindingStore(readDB, writeDB, table, errorWrapper, timeout, sqlbuild.Question),
		table:        table,
		writeDB:      writeDB,
		errorWrapper: errorWrapper,
	}
}
