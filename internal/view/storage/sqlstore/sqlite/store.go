/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// NewStore names the SQLite table with table(suffix) and returns the store build makes over it,
// writing through a [RetryWriteDB] over the write DB of dbs, reading through its read DB and mapping errors with [ErrorMapper].
func NewStore[V any](
	dbs *sqlstore.RWDB,
	table sqlstore.TableName,
	suffix string,
	build func(writeDB sqlstore.WriteDB, readDB *sql.DB, table string, errorWrapper driver.SQLErrorWrapper, timeout sqlstore.QueryTimeout) V,
) (V, error) {
	name, err := table(suffix)
	if err != nil {
		var zero V
		return zero, err
	}
	return build(NewRetryWriteDB(dbs.WriteDB), dbs.ReadDB, name, &ErrorMapper{}, sqlstore.QueryTimeout(dbs.QueryTimeout)), nil
}
