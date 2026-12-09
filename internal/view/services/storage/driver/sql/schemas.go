/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sql lists the schemas of the view SQL stores.
package sql

import (
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// Schemas returns the steps of every view store in both dialects, read from stores built on an
// empty RWDB: their constructors and Steps touch no database. The tables have the default names,
// so the steps are those of a node without a table prefix and match testdata/steps. The memory
// driver uses the SQLite stores.
func Schemas() []migrate.Schema {
	table, err := sqlstore.NewTableName("")
	if err != nil {
		panic(err) // the default formatter accepts the empty prefix
	}
	dbs := &sqlstore.RWDB{}
	return []migrate.Schema{
		migrate.NewSchema("kvs", migrate.SQLite, func() (migrate.Versioned, error) { return isqlite.NewKeyValueStore(dbs, table) }),
		migrate.NewSchema("binding", migrate.SQLite, func() (migrate.Versioned, error) { return isqlite.NewBindingStore(dbs, table) }),
		migrate.NewSchema("signerinfo", migrate.SQLite, func() (migrate.Versioned, error) { return isqlite.NewSignerInfoStore(dbs, table) }),
		migrate.NewSchema("auditinfo", migrate.SQLite, func() (migrate.Versioned, error) { return isqlite.NewAuditInfoStore(dbs, table) }),
		migrate.NewSchema("kvs", migrate.Postgres, func() (migrate.Versioned, error) { return ipostgres.NewKeyValueStore(dbs, table) }),
		migrate.NewSchema("binding", migrate.Postgres, func() (migrate.Versioned, error) { return ipostgres.NewBindingStore(dbs, table) }),
		migrate.NewSchema("signerinfo", migrate.Postgres, func() (migrate.Versioned, error) { return ipostgres.NewSignerInfoStore(dbs, table) }),
		migrate.NewSchema("auditinfo", migrate.Postgres, func() (migrate.Versioned, error) { return ipostgres.NewAuditInfoStore(dbs, table) }),
	}
}
