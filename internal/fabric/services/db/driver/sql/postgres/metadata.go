/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type MetadataStore struct {
	*common.MetadataStore
}

func NewMetadataStore(dbs *sqlstore.RWDB, table sqlstore.TableName) (*MetadataStore, error) {
	name, err := table("meta")
	if err != nil {
		return nil, err
	}
	return buildMetadataStore(dbs.ReadDB, dbs.WriteDB, name, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildMetadataStore(readDB, writeDB *sql.DB, table string, timeout sqlstore.QueryTimeout) *MetadataStore {
	return &MetadataStore{MetadataStore: common.NewMetadataStore(writeDB, readDB, table, &ipostgres.ErrorMapper{}, timeout)}
}
