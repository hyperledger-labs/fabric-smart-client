/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package storage builds the Fabric platform's endorser transaction, envelope and metadata
// stores on the configured persistence.
package storage

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewEndorseTxStore constructs the EndorseTxStore keyed by Key, using the persistence configured
// under "fsc.endorsetx.persistence" and resolved through d and opened under ctx.
func NewEndorseTxStore(ctx context.Context, cp vstore.Config, d multiplexed.Driver, params ...string) (*endorseTxStore, error) {
	s, err := openKeyDataStore(ctx, cp, "fsc.endorsetx.persistence", d.NewEndorseTx, params...)
	if err != nil {
		return nil, err
	}
	return &endorseTxStore{s}, nil
}

type endorseTxStore struct{ keyDataStore }

func (s *endorseTxStore) GetEndorseTx(ctx context.Context, key Key) ([]byte, error) {
	return s.get(ctx, key)
}

func (s *endorseTxStore) ExistsEndorseTx(ctx context.Context, key Key) (bool, error) {
	return s.exists(ctx, key)
}

func (s *endorseTxStore) PutEndorseTx(ctx context.Context, key Key, etx []byte) error {
	return s.put(ctx, key, etx)
}
