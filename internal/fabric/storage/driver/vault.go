/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type VaultMetadataValue struct {
	Version  driver.RawVersion
	Metadata vstore.Metadata
}

type TxStatusCode int32

const (
	TxStatusUnknown TxStatusCode = iota
	TxStatusValid
	TxStatusInvalid
	TxStatusBusy
)

type TxStatus struct {
	TxID    driver.TxID
	Code    TxStatusCode
	Message string
}

type (
	TxStatusIterator = iterators.Iterator[*TxStatus]
	TxStateIterator  = iterators.Iterator[*driver.VaultRead]
)

type VaultMetaWrites map[vstore.Namespace]map[vstore.PKey]VaultMetadataValue

type VaultWrites map[vstore.Namespace]map[vstore.PKey]driver.VaultValue

// TxWrites holds the state and metadata writes of one transaction.
// An empty TxID marks writes that belong to no transaction.
type TxWrites struct {
	TxID       driver.TxID
	Writes     VaultWrites
	MetaWrites VaultMetaWrites
}

type VaultReader interface {
	// GetStateMetadata returns the metadata for the given specific namespace - key pair.
	GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, driver.RawVersion, error)

	// GetState returns the state for the given specific namespace - key pair.
	GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*driver.VaultRead, error)

	// GetStates returns the states for the given specific namespace - key pairs.
	GetStates(ctx context.Context, namespace vstore.Namespace, keys ...vstore.PKey) (TxStateIterator, error)

	// GetStateRange returns the states of namespace with keys in [startKey, endKey),
	// sorted by key in byte order.
	GetStateRange(ctx context.Context, namespace vstore.Namespace, startKey, endKey vstore.PKey) (TxStateIterator, error)

	// GetAllStates returns all states for a given namespace. Only used for testing purposes.
	GetAllStates(ctx context.Context, namespace vstore.Namespace) (TxStateIterator, error)

	// GetLast returns the status of the latest non-pending transaction.
	GetLast(ctx context.Context) (*TxStatus, error)

	// GetTxStatus returns the status of the given transaction.
	GetTxStatus(ctx context.Context, txID driver.TxID) (*TxStatus, error)

	// GetTxStatuses returns the statuses of the given transactions.
	GetTxStatuses(ctx context.Context, txIDs ...driver.TxID) (TxStatusIterator, error)

	// GetAllTxStatuses returns the statuses of the all transactions in the vault.
	GetAllTxStatuses(ctx context.Context, pagination vstore.Pagination) (*vstore.PageIterator[*TxStatus], error)
}

// LockedVaultReader is a VaultReader with a lock on some or all entries.
type LockedVaultReader interface {
	VaultReader

	// Done releases the lock on the locked resources.
	Done() error
}

type VaultStore interface {
	VaultReader
	// NewTxLockVaultReader acquires a read lock on a specific transaction.
	// While holding this lock, other routines:
	// - cannot update the transaction states of the locked transactions (based on the isolation level passed)
	// - can read the locked states.
	NewTxLockVaultReader(ctx context.Context, txID driver.TxID, isolationLevel vstore.IsolationLevel) (LockedVaultReader, error)

	// NewGlobalLockVaultReader acquires a global exclusive read lock on the vault.
	// While holding this lock, other routines:
	// - cannot acquire this read lock (exclusive)
	// - cannot update any transaction states or statuses
	// - can read any transaction.
	NewGlobalLockVaultReader(ctx context.Context) (LockedVaultReader, error)

	// Store stores txs in one database transaction: each transaction is marked
	// driver.Valid, and its writes and metadata writes are applied in the order of txs,
	// so a later transaction overwrites an earlier one on the same key. A
	// transaction already driver.Valid keeps its status and its writes are not applied,
	// so storing it again cannot roll back a key a later transaction wrote.
	// Writes with an empty TxWrites.TxID belong to no transaction and are always applied.
	Store(ctx context.Context, txs ...TxWrites) error

	// SetStatuses sets the status and message for the given transactions.
	// A driver.Busy code leaves a driver.Valid status unchanged.
	SetStatuses(ctx context.Context, code TxStatusCode, message string, txIDs ...driver.TxID) error

	// Close closes the vault store.
	Close() error
}

// TxStatusCodeOf returns the status code that the vault stores for the Fabric validation code.
func TxStatusCodeOf(code driver.ValidationCode) TxStatusCode { return txStatusCodes[code] }

// ValidationCodeOf returns the Fabric validation code of a status code the vault stores.
func ValidationCodeOf(code TxStatusCode) driver.ValidationCode { return validationCodes[code] }

var (
	txStatusCodes = map[driver.ValidationCode]TxStatusCode{
		driver.Valid:   TxStatusValid,
		driver.Invalid: TxStatusInvalid,
		driver.Busy:    TxStatusBusy,
		driver.Unknown: TxStatusUnknown,
	}
	validationCodes = inverse(txStatusCodes)
)

func inverse[K, V comparable](in map[K]V) map[V]K {
	out := make(map[V]K, len(in))
	for k, v := range in {
		out[v] = k
	}
	return out
}
