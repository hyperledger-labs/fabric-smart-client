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

type MetadataStore struct {
	*common.MetadataStore
}

func NewMetadataStore(dbs *drivercommon.RWDB, table sqlcommon.TableName) (*MetadataStore, error) {
	name, err := table("meta")
	if err != nil {
		return nil, err
	}
	return buildMetadataStore(dbs.ReadDB, sqlite.NewRetryWriteDB(dbs.WriteDB), name, sqlcommon.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildMetadataStore(readDB *sql.DB, writeDB sqlcommon.WriteDB, table string, timeout sqlcommon.QueryTimeout) *MetadataStore {
	return &MetadataStore{MetadataStore: common.NewMetadataStore(writeDB, readDB, table, &sqlite.ErrorMapper{}, timeout)}
}
