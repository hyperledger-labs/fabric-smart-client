/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/identitystore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewAuditInfoStore returns the audit-info store over the Postgres table whose name ends in "aud".
func NewAuditInfoStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*identitystore.AuditInfoStore, error) {
	return ipostgres.NewStore(dbs, table, "aud", identitystore.NewAuditInfoStore)
}
