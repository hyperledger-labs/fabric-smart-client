/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// VaultRead is a key with the value and version stored under it.
type VaultRead struct {
	// Key is the key the value is stored under.
	Key vstore.PKey
	// Raw is the value stored under Key.
	Raw vstore.RawValue
	// Version is the encoded version of the value.
	Version RawVersion
}

// VersionedResultsIterator iterates over the [VaultRead] values of a range query.
type VersionedResultsIterator = iterators.Iterator[*VaultRead]

// QueryExecutor reads the committed state of a vault. Call Done when finished.
//
// Implemented by FSC only; methods may be added in minor releases.
type QueryExecutor interface {
	// GetState returns the committed value and version of key in namespace, or nil if
	// the key does not exist. A deleted key may come back as a VaultRead with empty
	// Raw instead of nil, so callers treat both alike.
	GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*VaultRead, error)
	// GetStateMetadata returns the committed metadata and version of key in
	// namespace. A driver that stores no metadata returns nil metadata.
	GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, RawVersion, error)
	// GetStateRange returns the states of namespace with keys in r, sorted by key in
	// byte order, or an error if the driver has no range queries. The results may
	// include deleted keys, with empty Raw.
	GetStateRange(ctx context.Context, namespace vstore.Namespace, r vstore.KeyRange) (VersionedResultsIterator, error)
	// Done releases the query executor.
	Done() error
}

// VaultValue is a committed value with its version.
type VaultValue struct {
	// Raw is the value.
	Raw vstore.RawValue
	// Version is the encoded version of the value.
	Version RawVersion
}

// TxValidationStatus is the validation status of a transaction, with a message
// that may say why it is invalid.
type TxValidationStatus struct {
	// TxID is the ID of the transaction.
	TxID TxID
	// ValidationCode is the validation status of the transaction.
	ValidationCode ValidationCode
	// Message may say why the transaction is invalid; it can be empty.
	Message string
}
