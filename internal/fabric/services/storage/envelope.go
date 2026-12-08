/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
)

// NewEnvelopeStore constructs the EnvelopeStore keyed by fdriver.Key, using the persistence configured
// under "fsc.envelope.persistence" and resolved through d and opened under ctx.
func NewEnvelopeStore(ctx context.Context, cp driver.Config, d multiplexed.Driver, params ...string) (*envelopeStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.envelope.persistence")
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
	e fdbdriver.EnvelopeStore
}

func (s *envelopeStore) GetEnvelope(ctx context.Context, key fdriver.Key) ([]byte, error) {
	return s.e.GetEnvelope(ctx, key.UniqueKey())
}

func (s *envelopeStore) ExistsEnvelope(ctx context.Context, key fdriver.Key) (bool, error) {
	return s.e.ExistsEnvelope(ctx, key.UniqueKey())
}

func (s *envelopeStore) PutEnvelope(ctx context.Context, key fdriver.Key, etx []byte) error {
	return s.e.PutEnvelope(ctx, key.UniqueKey(), etx)
}
