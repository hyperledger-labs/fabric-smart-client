/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/sqlstore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	vsqlstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewEndorseTxStore returns the endorsed-transaction store over the Postgres table whose name ends in "etx".
func NewEndorseTxStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*sqlstore.EndorseTxStore, error) {
	return ipostgres.NewStore(dbs, table, "etx", sqlstore.NewEndorseTxStore)
}

// NewEnvelopeStore returns the write-once envelope store over the Postgres table whose name ends in "env".
func NewEnvelopeStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*sqlstore.KeyDataStore, error) {
	return ipostgres.NewStore(dbs, table, "env", sqlstore.NewWriteOnceStore)
}

// NewMetadataStore returns the first-wins metadata store over the Postgres table whose name ends in "meta".
func NewMetadataStore(dbs *vsqlstore.RWDB, table vsqlstore.TableName) (*sqlstore.KeyDataStore, error) {
	return ipostgres.NewStore(dbs, table, "meta", sqlstore.NewFirstWinsStore)
}
