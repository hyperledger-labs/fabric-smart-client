/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/vault.go -fake-name Vault . Vault

// Vault models a key value store that can be updated by committing rwsets.
type Vault interface {
	// NewQueryExecutor gives handle to a query executor.
	// A client can obtain more than one 'QueryExecutor's for parallel execution.
	// Any synchronization should be performed at the implementation level if required.
	NewQueryExecutor(ctx context.Context) (QueryExecutor, error)

	// NewRWSet returns a RWSet for this ledger.
	// A client may obtain more than one such simulator; they are made unique
	// by way of the supplied txid.
	NewRWSet(ctx context.Context, txID TxID) (RWSet, error)

	// NewRWSetFromBytes creates a new RWSet in the vault for this ledger whose content is unmarshalled
	// from the passed bytes.
	// A client may obtain more than one such simulator; they are made unique
	// by way of the supplied txid.
	// Example: alice creates a new RWSet using NewRWSet and marshals and sends the serialized RW set to bob.
	// Then bob creates an identical RWSet using NewRWSetFromBytes with the marshaled RW set from alice.
	NewRWSetFromBytes(ctx context.Context, txID TxID, rwset []byte) (RWSet, error)

	Status(ctx context.Context, txID TxID) (ValidationCode, string, error)

	Statuses(ctx context.Context, txIDs ...TxID) ([]TxValidationStatus, error)

	// InspectRWSet returns an ephemeral RWSet for this ledger whose content is unmarshalled
	// from the passed bytes.
	// If namespaces is not empty, the returned RWSet will be filtered by the passed namespaces.
	InspectRWSet(ctx context.Context, rwset []byte, namespaces ...vstore.Namespace) (RWSet, error)
	Close() error
}
