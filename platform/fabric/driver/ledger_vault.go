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
	Key     vstore.PKey
	Raw     vstore.RawValue
	Version RawVersion
}

type VersionedResultsIterator = iterators.Iterator[*VaultRead]

type QueryExecutor interface {
	GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*VaultRead, error)
	GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, RawVersion, error)
	// GetStateRange returns the states of namespace with keys in [startKey, endKey),
	// sorted by key in byte order.
	GetStateRange(ctx context.Context, namespace vstore.Namespace, startKey, endKey vstore.PKey) (VersionedResultsIterator, error)
	Done() error
}

type VaultValue struct {
	Raw     vstore.RawValue
	Version RawVersion
}

type TxValidationStatus struct {
	TxID           TxID
	ValidationCode ValidationCode
	Message        string
}
