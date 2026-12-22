/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/db"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var ncProvider = db.NewTableNameCreator("fsc")

// TableName returns the name of a store's table from the suffix the store
// gives it, such as "kvs". It fails if suffix is empty or holds a character other
// than letters and '_'.
type TableName func(suffix string) (string, error)

// PersistenceConstructor builds a store over dbs that names its tables with table.
type PersistenceConstructor[V DBObject] func(dbs *RWDB, table TableName) (V, error)

// NewTableName returns the TableName of the stores of a persistence with the
// table prefix prefix: "<prefix>_<params>_<suffix>", with prefix "fsc" if
// empty. params keep the names of stores that share a prefix distinct, such as
// the vaults of different channels: each param is escaped on its own and the
// params are joined with "__". Only the prefix is lowercased. It fails if
// prefix is too long or holds a character other than letters and '_'; the
// TableName fails if a param holds a character other than letters, digits, '-'
// and '.'.
func NewTableName(prefix string, params ...string) (TableName, error) {
	nc, err := ncProvider.GetFormatter(prefix)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get table name formatter for prefix [%s]", prefix)
	}
	return func(suffix string) (string, error) { return nc.Format(suffix, params...) }, nil
}
