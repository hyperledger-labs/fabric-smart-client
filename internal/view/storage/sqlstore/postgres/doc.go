/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package postgres holds the Postgres key-value store the public postgres driver builds, the
// primary-key helpers and the mapping of Postgres errors onto the storage driver
// sentinels.
package postgres

import "github.com/hyperledger-labs/fabric-smart-client/pkg/logging"

var logger = logging.MustGetLogger()
