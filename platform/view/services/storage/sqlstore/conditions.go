/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"database/sql"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type IsolationLevelMapper interface {
	Map(level driver.IsolationLevel) (sql.IsolationLevel, error)
}
