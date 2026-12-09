/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type AuditInfoStore struct {
	*isqlstore.AuditInfoStore
}

func NewAuditInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*AuditInfoStore, error) {
	name, err := table("aud")
	if err != nil {
		return nil, err
	}
	return buildAuditInfoStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildAuditInfoStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *AuditInfoStore {
	return &AuditInfoStore{AuditInfoStore: isqlstore.NewAuditInfoStore(writeDB, readDB, table, &ErrorMapper{}, timeout)}
}
