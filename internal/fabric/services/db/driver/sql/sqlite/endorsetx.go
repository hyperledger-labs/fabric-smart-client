/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	drivercommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

type EndorseTxStore struct {
	*common.EndorseTxStore
}

func NewEndorseTxStore(dbs *drivercommon.RWDB, table sqlcommon.TableName) (*EndorseTxStore, error) {
	name, err := table("etx")
	if err != nil {
		return nil, err
	}
	return buildEndorseTxStore(dbs.ReadDB, sqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlcommon.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEndorseTxStore(readDB *sql.DB, writeDB sqlcommon.WriteDB, table string, timeout sqlcommon.QueryTimeout) *EndorseTxStore {
	return &EndorseTxStore{EndorseTxStore: common.NewEndorseTxStore(writeDB, readDB, table, &sqlite.ErrorMapper{}, timeout)}
}
