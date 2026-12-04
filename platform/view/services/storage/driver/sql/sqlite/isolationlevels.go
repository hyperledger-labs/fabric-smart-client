/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var IsolationLevels = isolationLevelMapper{
	dbdriver.LevelDefault:      sql.LevelDefault,
	dbdriver.LevelSerializable: sql.LevelSerializable,
}

type isolationLevelMapper map[dbdriver.IsolationLevel]sql.IsolationLevel

func (m isolationLevelMapper) Map(level dbdriver.IsolationLevel) (sql.IsolationLevel, error) {
	il, ok := m[level]
	if !ok {
		return 0, errors.Errorf("isolation level [%d] not defined for sqlite", level)
	}
	return il, nil
}
