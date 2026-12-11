/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type GetStateOpt int

const (
	FromStorage GetStateOpt = iota
	FromIntermediate
	FromBoth
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/rwset.go -fake-name RWSet . RWSet

// RWSet models a namespaced versioned read-write set. A method that reads the vault or the
// ledger, or that may query it the first time it touches a namespace (on Chaguar, the writes
// and AddReadAt), takes the caller's context first and fails once it ends.
type RWSet interface {
	IsClosed() bool

	// AddReadAt adds a read dependency for the given namespace and key at the given version.
	AddReadAt(ctx context.Context, ns vstore.Namespace, key string, version RawVersion) error

	// SetState sets the given value for the given namespace and key.
	SetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, value vstore.RawValue) error

	GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...GetStateOpt) (vstore.RawValue, error)

	// GetDirectState returns the committed value of the key, ignoring the reads and writes of
	// this RWSet.
	GetDirectState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.RawValue, error)

	// DeleteState deletes the given namespace and key.
	DeleteState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) error

	GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...GetStateOpt) (vstore.Metadata, error)

	// SetStateMetadata sets the metadata associated with an existing key-tuple <namespace, key>.
	SetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, metadata vstore.Metadata) error

	GetReadKeyAt(ns vstore.Namespace, i int) (vstore.PKey, error)

	// GetReadVersion returns the version at which this rwset reads the key in the namespace ns.
	// It returns an error if this rwset holds no read of the key.
	GetReadVersion(ns vstore.Namespace, key vstore.PKey) (RawVersion, error)

	// GetReadAt returns the i-th read (key, value) in the namespace ns of this rwset, with
	// the value loaded from the ledger. On a Fabric network it returns an error if the key's
	// version in the ledger does not match the version of the read; a Chaguar network
	// returns the committed value without that check.
	GetReadAt(ctx context.Context, ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error)

	// GetWriteAt returns the i-th write (key, value) in the namespace ns of this rwset.
	GetWriteAt(ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error)

	// NumReads returns the number of reads in the namespace ns  of this rwset.
	NumReads(ns vstore.Namespace) int

	// NumWrites returns the number of writes in the namespace ns of this rwset.
	NumWrites(ns vstore.Namespace) int

	// Namespaces returns the namespace labels in this rwset.
	Namespaces() []vstore.Namespace

	Bytes() ([]byte, error)

	Done()

	Equals(rws any, nss ...vstore.Namespace) error
}
