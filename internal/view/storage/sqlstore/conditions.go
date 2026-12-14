/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// IsolationLevelMapper maps a storage isolation level to the database/sql level of a database.
type IsolationLevelMapper interface {
	// Map returns the database/sql level of level, or an error if the database does not
	// support it.
	Map(level driver.IsolationLevel) (sql.IsolationLevel, error)
}
