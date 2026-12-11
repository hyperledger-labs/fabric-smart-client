/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"

	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewEnvelopeStore constructs the EnvelopeStore keyed by Key, using the persistence configured
// under "fsc.envelope.persistence" and resolved through d and opened under ctx.
func NewEnvelopeStore(ctx context.Context, cp vstore.Config, d multiplexed.Driver, params ...string) (*envelopeStore, error) {
	name, err := vstore.GetPersistenceName(cp, "fsc.envelope.persistence")
	if err != nil {
		return nil, err
	}
	e, err := d.NewEnvelope(ctx, name, params...)
	if err != nil {
		return nil, err
	}
	return &envelopeStore{e: e}, nil
}

type envelopeStore struct {
	e fstore.EnvelopeStore
}

func (s *envelopeStore) GetEnvelope(ctx context.Context, key Key) ([]byte, error) {
	return s.e.GetEnvelope(ctx, key.UniqueKey())
}

func (s *envelopeStore) ExistsEnvelope(ctx context.Context, key Key) (bool, error) {
	return s.e.ExistsEnvelope(ctx, key.UniqueKey())
}

func (s *envelopeStore) PutEnvelope(ctx context.Context, key Key, etx []byte) error {
	return s.e.PutEnvelope(ctx, key.UniqueKey(), etx)
}
