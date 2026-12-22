/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// GetStateOpt selects where [RWSet.GetState] and [RWSet.GetStateMetadata] read
// from.
type GetStateOpt int

const (
	// FromStorage reads the committed value and records the read in the RWSet.
	FromStorage GetStateOpt = iota
	// FromIntermediate reads the value the RWSet itself has written, if any.
	FromIntermediate
	// FromBoth reads the value the RWSet has written, and the committed value if
	// the RWSet has not written the key.
	FromBoth
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/rwset.go -fake-name RWSet . RWSet

// RWSet models a namespaced versioned read-write set. A method that reads the vault or the
// ledger, or that may query it the first time it touches a namespace (on some drivers, the
// writes and AddReadAt), takes the caller's context first and fails once it ends.
//
// Implemented by FSC only; methods may be added in minor releases.
type RWSet interface {
	// IsClosed reports whether this RWSet has been closed.
	IsClosed() bool

	// AddReadAt adds a read dependency for the given namespace and key at the given version.
	AddReadAt(ctx context.Context, ns vstore.Namespace, key string, version RawVersion) error

	// SetState sets the given value for the given namespace and key.
	SetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, value vstore.RawValue) error

	// GetState returns the value of key in namespace, read from where the single
	// [GetStateOpt] in opts says, or nil if there is none. Without an option a
	// Fabric RWSet reads as with FromStorage, so it ignores its own write, and a
	// Chaguar RWSet as with FromBoth. On Fabric, an RWSet from InspectRWSet reads only
	// its own writes, whatever the option. It returns an error for more than one option or
	// an unknown one. A read of the committed value fails if the key changed since
	// this RWSet first read it.
	GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...GetStateOpt) (vstore.RawValue, error)

	// GetDirectState returns the committed value of the key, ignoring the reads and writes of
	// this RWSet. On Fabric, an RWSet from InspectRWSet has no ledger and returns an error.
	GetDirectState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.RawValue, error)

	// DeleteState deletes the given namespace and key.
	DeleteState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) error

	// GetStateMetadata returns the metadata of key in namespace, read from where the
	// single [GetStateOpt] in opts says, or nil if there is none. Options work as
	// for GetState, on the metadata. On Fabric, FromBoth returns the metadata the
	// RWSet writes, nil if the RWSet deletes key, and otherwise the committed
	// metadata, which a write of only the key's value keeps. On Chaguar the committed
	// metadata is the field mapping this node stored for the committed value, and
	// reading it records no read.
	GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, opts ...GetStateOpt) (vstore.Metadata, error)

	// SetStateMetadata sets the metadata associated with an existing key-tuple <namespace, key>.
	SetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey, metadata vstore.Metadata) error

	// GetReadKeyAt returns the key of the i-th read in the namespace ns of this rwset.
	// It returns an error if there is no such read.
	GetReadKeyAt(ns vstore.Namespace, i int) (vstore.PKey, error)

	// GetReadVersion returns the version at which this rwset reads the key in the namespace ns.
	// It returns an error if this rwset holds no read of the key.
	GetReadVersion(ns vstore.Namespace, key vstore.PKey) (RawVersion, error)

	// GetReadAt returns the i-th read (key, value) in the namespace ns of this rwset, with
	// the value loaded from the ledger. It returns an error if the key's committed version
	// does not match the version of the read; a key absent from the ledger matches a read
	// of a key that did not exist. On Fabric, an rwset from Vault.InspectRWSet has no ledger
	// and its GetReadAt returns an error; use GetReadKeyAt and GetReadVersion. On Chaguar it
	// reads the ledger like any other rwset, so once its transaction has committed, a key it
	// both read and wrote is at a new version and GetReadAt returns an error for it.
	GetReadAt(ctx context.Context, ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error)

	// GetWriteAt returns the i-th write (key, value) in the namespace ns of this rwset.
	GetWriteAt(ns vstore.Namespace, i int) (vstore.PKey, vstore.RawValue, error)

	// NumReads returns the number of reads in the namespace ns  of this rwset.
	NumReads(ns vstore.Namespace) int

	// NumWrites returns the number of writes in the namespace ns of this rwset.
	NumWrites(ns vstore.Namespace) int

	// Namespaces returns, in no order, every namespace this rwset reads, writes or
	// writes metadata in.
	Namespaces() []vstore.Namespace

	// Bytes returns the serialized rwset, which [Vault.NewRWSetFromBytes] reads.
	// On Fabric, an RWSet from InspectRWSet returns an error.
	Bytes() ([]byte, error)

	// Done releases what this RWSet holds. Call it when finished with the RWSet.
	Done()

	// Equals returns nil if rws, an RWSet of the same driver, has the same reads,
	// writes and metadata writes as this one in the namespaces nss, or in all
	// namespaces if nss is empty. On Chaguar the namespace versions must match too.
	// Otherwise it returns an error that says what differs.
	Equals(rws any, nss ...vstore.Namespace) error
}
