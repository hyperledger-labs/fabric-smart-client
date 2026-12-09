/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
)

// Opts returns the connection options of the in-memory SQLite database whose
// tables are named after params.
func Opts(params ...string) sqlite.Opts {
	return sqlite.Opts{
		DataSource:      "file::memory:?cache=shared",
		SkipPragmas:     false,
		MaxOpenConns:    10,
		MaxIdleConns:    sqlstore.DefaultMaxIdleConns,
		MaxIdleTime:     sqlstore.DefaultMaxIdleTime,
		TablePrefix:     "",
		TableNameParams: params,
	}
}

// Config returns the SQLite persistence configuration of the in-memory database
// whose tables are named after params.
func Config(params ...string) sqlite.Config {
	return sqlite.Config{
		DataSource:      "file::memory:?cache=shared",
		SkipPragmas:     false,
		MaxOpenConns:    10,
		MaxIdleConns:    new(sqlstore.DefaultMaxIdleConns),
		MaxIdleTime:     new(sqlstore.DefaultMaxIdleTime),
		SkipCreateTable: false,
		TablePrefix:     "",
		TableNameParams: params,
	}
}
