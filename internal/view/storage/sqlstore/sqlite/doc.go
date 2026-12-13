/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sqlite holds the SQLite key-value store the public sqlite driver builds, the
// primary-key helpers and the mapping of SQLite errors onto the storage driver
// sentinels.
package sqlite

import "github.com/hyperledger-labs/fabric-smart-client/pkg/logging"

var logger = logging.MustGetLogger()
