/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// The ledger identifiers of the Fabric contracts.
type (
	// TxID is a transaction ID.
	TxID = string
	// BlockNum is the number of a block.
	BlockNum = uint64
	// TxNum is the position of a transaction in its block.
	TxNum = uint64
	// RawVersion is the encoded version of a key in the vault.
	RawVersion = []byte
)
