/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type NamedDriver = dbdriver.NamedDriver[Driver]

// MetadataStore stores transaction metadata by key. The first value written
// under a key wins; a later PutMetadata returns nil and keeps it.
type MetadataStore interface {
	GetMetadata(ctx context.Context, key string) ([]byte, error)
	ExistMetadata(ctx context.Context, key string) (bool, error)
	PutMetadata(ctx context.Context, key string, transientMap []byte) error
}

// EnvelopeStore stores transaction envelopes by key. It is write-once:
// PutEnvelope with the bytes already stored returns nil, and with different
// bytes returns an error wrapping [dbdriver.ErrConflict] and keeps the stored value.
type EnvelopeStore interface {
	GetEnvelope(ctx context.Context, key string) ([]byte, error)
	ExistsEnvelope(ctx context.Context, key string) (bool, error)
	PutEnvelope(ctx context.Context, key string, env []byte) error
}

// EndorseTxStore stores endorsed transactions by key. It is write-once with
// the same semantics as [EnvelopeStore]; a caller that may store a re-signed
// copy of the same transaction compares the two records on conflict.
type EndorseTxStore interface {
	GetEndorseTx(ctx context.Context, key string) ([]byte, error)
	ExistsEndorseTx(ctx context.Context, key string) (bool, error)
	PutEndorseTx(ctx context.Context, key string, etx []byte) error
}

type Driver interface {
	// NewEndorseTx returns a new EndorseTxStore for the passed data source and config
	NewEndorseTx(context.Context, dbdriver.PersistenceName, ...string) (EndorseTxStore, error)
	// NewMetadata returns a new MetadataStore for the passed data source and config
	NewMetadata(context.Context, dbdriver.PersistenceName, ...string) (MetadataStore, error)
	// NewEnvelope returns a new EnvelopeStore for the passed data source and config
	NewEnvelope(context.Context, dbdriver.PersistenceName, ...string) (EnvelopeStore, error)
	// NewVault returns a new VaultStore for the passed data source and config
	NewVault(context.Context, dbdriver.PersistenceName, ...string) (driver.VaultStore, error)
}
