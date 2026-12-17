/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// DriversGroup is the dig group the Fabric module provides the storage drivers of the
// Fabric stores into, by the persistence type that selects them. Two drivers of one name in
// it fail the node at startup.
const DriversGroup = "fabric-db-drivers"

// NamedDriver is a Fabric storage Driver registered for the persistences of type Name.
type NamedDriver = vstore.NamedDriver[Driver]

// KeyDataStore stores data by key. What PutData does when the key already has a value depends
// on the store: see [MetadataStore], [EnvelopeStore] and [EndorseTxStore]. The three are aliases
// of KeyDataStore, so the type does not tell which rule a store follows; the godoc of each
// [Driver] method names the rule of the store it returns.
type KeyDataStore interface {
	GetData(ctx context.Context, key string) ([]byte, error)
	ExistData(ctx context.Context, key string) (bool, error)
	PutData(ctx context.Context, key string, data []byte) error
}

// MetadataStore stores transaction metadata by key. The first value written
// under a key wins; a later PutData returns nil and keeps it, as transient
// data is stored again during multi-step endorsement.
type MetadataStore = KeyDataStore

// EnvelopeStore stores transaction envelopes by key. It is write-once:
// PutData with the bytes already stored returns nil, and with different
// bytes returns an error wrapping [vstore.ErrConflict] and keeps the stored value.
type EnvelopeStore = KeyDataStore

// EndorseTxStore stores endorsed transactions by key. It is write-once with
// the same semantics as [EnvelopeStore]; a caller that may store a re-signed
// copy of the same transaction compares the two records on conflict.
type EndorseTxStore = KeyDataStore

type Driver interface {
	// NewEndorseTx returns the write-once EndorseTxStore of the named persistence; params name
	// its table.
	NewEndorseTx(context.Context, vstore.PersistenceName, ...string) (EndorseTxStore, error)
	// NewMetadata returns the MetadataStore of the named persistence, which keeps the first
	// value written under a key; params name its table.
	NewMetadata(context.Context, vstore.PersistenceName, ...string) (MetadataStore, error)
	// NewEnvelope returns the write-once EnvelopeStore of the named persistence; params name
	// its table.
	NewEnvelope(context.Context, vstore.PersistenceName, ...string) (EnvelopeStore, error)
	// NewVault returns a new VaultStore for the passed data source and config.
	NewVault(context.Context, vstore.PersistenceName, ...string) (VaultStore, error)
}
