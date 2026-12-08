/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/db"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
)

var ncProvider = db.NewTableNameCreator("fsc")

// TableName returns the name of a store's table from the suffix the store
// gives it, such as "kvs". It fails if suffix is not a valid identifier.
type TableName func(suffix string) (string, error)

// PersistenceConstructor builds a store over dbs that names its tables with table.
type PersistenceConstructor[V common.DBObject] func(dbs *common.RWDB, table TableName) (V, error)

type TracingConfig struct{}

// NewTableName returns the TableName of the stores of a persistence with the
// table prefix prefix: "<prefix>_<params>_<suffix>", with prefix "fsc" if
// empty. params keep the names of stores that share a prefix distinct, such as
// the vaults of different channels. It fails if prefix is not a valid
// identifier; the TableName fails if a param is not.
func NewTableName(prefix string, params ...string) (TableName, error) {
	nc, err := ncProvider.GetFormatter(prefix)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get table name formatter for prefix [%s]", prefix)
	}
	return func(suffix string) (string, error) { return nc.Format(suffix, params...) }, nil
}
