/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/storage/sqlbuild"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type BindingStore struct {
	*identitystore.BindingStore
	table        string
	writeDB      *sql.DB
	errorWrapper driver.SQLErrorWrapper
}

func NewBindingStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*BindingStore, error) {
	name, err := table("bind")
	if err != nil {
		return nil, err
	}
	return buildBindingStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildBindingStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *BindingStore {
	errorWrapper := &ipostgres.ErrorMapper{}
	return &BindingStore{
		BindingStore: identitystore.NewBindingStore(readDB, writeDB, table, errorWrapper, timeout, sqlbuild.Dollar),
		table:        table,
		writeDB:      writeDB,
		errorWrapper: errorWrapper,
	}
}
