/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
	"fmt"

	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type Key struct {
	Network string
	Channel string
	TxID    dbdriver.TxID
}

func (k Key) UniqueKey() string {
	return fmt.Sprintf("%s.%s.%s", k.Network, k.Channel, k.TxID)
}

// MetadataStore stores transaction metadata by key. The first value written
// under a key wins; a later PutMetadata returns nil and keeps it.
type MetadataStore interface {
	GetMetadata(ctx context.Context, key Key) (TransientMap, error)
	ExistMetadata(ctx context.Context, key Key) (bool, error)
	PutMetadata(ctx context.Context, key Key, transientMap TransientMap) error
}

// EnvelopeStore stores transaction envelopes by key. It is write-once:
// PutEnvelope with the bytes already stored returns nil, and with different
// bytes returns an error wrapping [dbdriver.ErrConflict] and keeps the stored value.
type EnvelopeStore interface {
	GetEnvelope(ctx context.Context, key Key) ([]byte, error)
	ExistsEnvelope(ctx context.Context, key Key) (bool, error)
	PutEnvelope(ctx context.Context, key Key, env []byte) error
}

// EndorseTxStore stores endorsed transactions by key. It is write-once with
// the same semantics as [EnvelopeStore]; a caller that may store a re-signed
// copy of the same transaction compares the two records on conflict.
type EndorseTxStore interface {
	GetEndorseTx(ctx context.Context, key Key) ([]byte, error)
	ExistsEndorseTx(ctx context.Context, key Key) (bool, error)
	PutEndorseTx(ctx context.Context, key Key, etx []byte) error
}
