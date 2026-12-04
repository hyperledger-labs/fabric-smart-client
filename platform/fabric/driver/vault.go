/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
)

type (
	BlockNum = driver.BlockNum
	TxID     = driver.TxID
	TxNum    = driver.TxNum
)

type Vault interface {
	driver.Vault[ValidationCode]

	// InspectRWSet returns an ephemeral RWSet for this ledger whose content is unmarshalled
	// from the passed bytes.
	// If namespaces is not empty, the returned RWSet will be filtered by the passed namespaces
	InspectRWSet(ctx context.Context, rwset []byte, namespaces ...driver.Namespace) (RWSet, error)
	RWSExists(ctx context.Context, id driver.TxID) bool
	Match(ctx context.Context, id driver.TxID, results []byte) error
	Close() error
}
