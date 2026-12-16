/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewAuditInfoStore returns the audit-info store over the SQLite table whose name ends in "aud".
func NewAuditInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*identitystore.AuditInfoStore, error) {
	return isqlite.NewStore(dbs, table, "aud", identitystore.NewAuditInfoStore)
}
