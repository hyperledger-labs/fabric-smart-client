/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

type MetadataStore struct {
	*sqlstore.MetadataStore
}

func NewMetadataStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*MetadataStore, error) {
	name, err := table("meta")
	if err != nil {
		return nil, err
	}
	return buildMetadataStore(dbs.ReadDB, dbs.WriteDB, name, vsqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildMetadataStore(readDB, writeDB *sql.DB, table string, timeout vsqlstore.QueryTimeout) *MetadataStore {
	return &MetadataStore{MetadataStore: sqlstore.NewMetadataStore(writeDB, readDB, table, &ipostgres.ErrorMapper{}, timeout)}
}
