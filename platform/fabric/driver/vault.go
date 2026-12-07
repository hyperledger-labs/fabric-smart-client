/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

type Vault interface {
	BaseVault

	// InspectRWSet returns an ephemeral RWSet for this ledger whose content is unmarshalled
	// from the passed bytes.
	// If namespaces is not empty, the returned RWSet will be filtered by the passed namespaces
	InspectRWSet(ctx context.Context, rwset []byte, namespaces ...Namespace) (RWSet, error)
	RWSExists(ctx context.Context, id TxID) bool
	Match(ctx context.Context, id TxID, results []byte) error
	Close() error
}
