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

type EnvelopeStore struct {
	*sqlstore.EnvelopeStore
}

func NewEnvelopeStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*EnvelopeStore, error) {
	name, err := table("env")
	if err != nil {
		return nil, err
	}
	return buildEnvelopeStore(dbs.ReadDB, dbs.WriteDB, name, vsqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}

func buildEnvelopeStore(readDB, writeDB *sql.DB, table string, timeout vsqlstore.QueryTimeout) *EnvelopeStore {
	return &EnvelopeStore{EnvelopeStore: sqlstore.NewEnvelopeStore(writeDB, readDB, table, &ipostgres.ErrorMapper{}, timeout)}
}
