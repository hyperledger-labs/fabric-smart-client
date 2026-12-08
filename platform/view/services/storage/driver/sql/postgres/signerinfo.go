/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

type SignerInfoStore struct {
	*sqlcommon.SignerInfoStore
}

func NewSignerInfoStore(dbs *drivercommon.RWDB, table sqlcommon.TableName) (*SignerInfoStore, error) {
	name, err := table("sign")
	if err != nil {
		return nil, err
	}
	return buildSignerInfoStore(dbs.ReadDB, dbs.WriteDB, name, sqlcommon.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildSignerInfoStore(readDB, writeDB *sql.DB, table string, timeout sqlcommon.QueryTimeout) *SignerInfoStore {
	return &SignerInfoStore{SignerInfoStore: sqlcommon.NewSignerInfoStore(writeDB, readDB, table, &ErrorMapper{}, timeout, sqlcommon.DollarPlaceholder)}
}
