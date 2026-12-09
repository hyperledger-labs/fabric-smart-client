/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package postgres holds the Postgres stores the public postgres driver builds: the
// key-value, binding, signer-info and audit-info stores, the primary-key helpers
// and the mapping of Postgres errors onto the storage driver sentinels.
package postgres

import "github.com/hyperledger-labs/fabric-smart-client/pkg/logging"

var logger = logging.MustGetLogger()
