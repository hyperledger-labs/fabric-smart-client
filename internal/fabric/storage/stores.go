/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Key names the record of one transaction in a Fabric store.
type Key struct {
	Network string
	Channel string
	TxID    driver.TxID
}

// UniqueKey joins the fields of k into the string a store keys its record by.
func (k Key) UniqueKey() string {
	return fmt.Sprintf("%s.%s.%s", k.Network, k.Channel, k.TxID)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../mock/metadata_store.go -fake-name MetadataStore . MetadataStore

// MetadataStore stores transaction metadata by key. The first value written
// under a key wins; a later PutMetadata returns nil and keeps it.
type MetadataStore interface {
	GetMetadata(ctx context.Context, key Key) (driver.TransientMap, error)
	ExistMetadata(ctx context.Context, key Key) (bool, error)
	PutMetadata(ctx context.Context, key Key, transientMap driver.TransientMap) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../mock/envelope_store.go -fake-name EnvelopeStore . EnvelopeStore

// EnvelopeStore stores transaction envelopes by key. It is write-once:
// PutEnvelope with the bytes already stored returns nil, and with different
// bytes returns an error wrapping
// [github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.ErrConflict]
// and keeps the stored value.
type EnvelopeStore interface {
	GetEnvelope(ctx context.Context, key Key) ([]byte, error)
	ExistsEnvelope(ctx context.Context, key Key) (bool, error)
	PutEnvelope(ctx context.Context, key Key, env []byte) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../mock/endorse_tx_store.go -fake-name EndorseTxStore . EndorseTxStore

// EndorseTxStore stores endorsed transactions by key. It is write-once with
// the same semantics as [EnvelopeStore]; a caller that may store a re-signed
// copy of the same transaction compares the two records on conflict.
type EndorseTxStore interface {
	GetEndorseTx(ctx context.Context, key Key) ([]byte, error)
	ExistsEndorseTx(ctx context.Context, key Key) (bool, error)
	PutEndorseTx(ctx context.Context, key Key, etx []byte) error
}
