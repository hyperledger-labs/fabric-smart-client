/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
)

// ErrorMapper maps modernc SQLite errors onto the sentinels of the storage driver package,
// so that callers match them with errors.Is independently of the backend.
type ErrorMapper struct{}

// WrapError returns err wrapped around the sentinel it maps to, or err unchanged
// if none matches.
func (*ErrorMapper) WrapError(err error) error {
	return (&isqlite.ErrorMapper{}).WrapError(err)
}
