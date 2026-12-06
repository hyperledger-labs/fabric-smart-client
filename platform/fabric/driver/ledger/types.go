/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package ledger defines the ledger abstractions that Fabric and Chaguar share,
// generic over the validation code: vault, read-write set, transaction status
// and finality listeners. platform/fabric/driver instantiates them for Fabric.
package ledger

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"

// The key, value and transaction types of the ledger are those of the view driver.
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
