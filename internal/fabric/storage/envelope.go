/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewEnvelopeStore constructs the EnvelopeStore keyed by Key, using the persistence configured
// under "fsc.envelope.persistence" and resolved through d and opened under ctx.
func NewEnvelopeStore(ctx context.Context, cp vstore.Config, d multiplexed.Driver, params ...string) (*envelopeStore, error) {
	s, err := openKeyDataStore(ctx, cp, "fsc.envelope.persistence", d.NewEnvelope, params...)
	if err != nil {
		return nil, err
	}
	return &envelopeStore{s}, nil
}

type envelopeStore struct{ keyDataStore }

func (s *envelopeStore) GetEnvelope(ctx context.Context, key Key) ([]byte, error) {
	return s.get(ctx, key)
}

func (s *envelopeStore) ExistsEnvelope(ctx context.Context, key Key) (bool, error) {
	return s.exists(ctx, key)
}

func (s *envelopeStore) PutEnvelope(ctx context.Context, key Key, env []byte) error {
	return s.put(ctx, key, env)
}
