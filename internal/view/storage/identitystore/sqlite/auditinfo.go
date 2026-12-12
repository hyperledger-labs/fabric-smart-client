/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type AuditInfoStore struct {
	*identitystore.AuditInfoStore
}

func NewAuditInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*AuditInfoStore, error) {
	name, err := table("aud")
	if err != nil {
		return nil, err
	}
	return buildAuditInfoStore(dbs.ReadDB, isqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildAuditInfoStore(readDB *sql.DB, writeDB sqlstore.WriteDB, table string, timeout sqlstore.QueryTimeout) *AuditInfoStore {
	return &AuditInfoStore{AuditInfoStore: identitystore.NewAuditInfoStore(writeDB, readDB, table, &isqlite.ErrorMapper{}, timeout)}
}
