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

type EnvelopeStore struct {
	*common.EnvelopeStore
}

func NewEnvelopeStore(dbs *drivercommon.RWDB, table sqlcommon.TableName) (*EnvelopeStore, error) {
	name, err := table("env")
	if err != nil {
		return nil, err
	}
	return buildEnvelopeStore(dbs.ReadDB, sqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlcommon.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEnvelopeStore(readDB *sql.DB, writeDB sqlcommon.WriteDB, table string, timeout sqlcommon.QueryTimeout) *EnvelopeStore {
	return &EnvelopeStore{EnvelopeStore: common.NewEnvelopeStore(writeDB, readDB, table, &sqlite.ErrorMapper{}, timeout)}
}
