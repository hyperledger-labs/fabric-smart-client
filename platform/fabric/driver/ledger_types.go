/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver holds the contracts of the Fabric platform: networks, channels,
// transactions and their services, and the ledger contracts Fabric and Chaguar
// share: vault, read-write set, transaction status and finality listeners.
package driver

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"

// The key, value and transaction types of the ledger are those of the storage driver.
type (
	TxID       = driver.TxID
	BlockNum   = driver.BlockNum
	TxNum      = driver.TxNum
	Namespace  = driver.Namespace
	PKey       = driver.PKey
	RawValue   = driver.RawValue
	RawVersion = driver.RawVersion
	Metadata   = driver.Metadata
)
