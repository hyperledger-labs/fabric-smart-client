/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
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
	return buildAuditInfoStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildAuditInfoStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *AuditInfoStore {
	return &AuditInfoStore{AuditInfoStore: identitystore.NewAuditInfoStore(writeDB, readDB, table, &ipostgres.ErrorMapper{}, timeout)}
}
