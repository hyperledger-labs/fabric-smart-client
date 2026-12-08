/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package storage builds the Fabric platform's endorser transaction, envelope and metadata
// stores on the configured persistence.
package storage

import (
	"context"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
)

// NewEndorseTxStore constructs the EndorseTxStore keyed by fdriver.Key, using the persistence configured
// under "fsc.endorsetx.persistence" and resolved through d and opened under ctx.
func NewEndorseTxStore(ctx context.Context, cp driver.Config, d multiplexed.Driver, params ...string) (*endorseTxStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.endorsetx.persistence")
	if err != nil {
		return nil, err
	}
	e, err := d.NewEndorseTx(ctx, name, params...)
	if err != nil {
		return nil, err
	}
	return &endorseTxStore{e: e}, nil
}

type endorseTxStore struct {
	e fdbdriver.EndorseTxStore
}

func (s *endorseTxStore) GetEndorseTx(ctx context.Context, key fdriver.Key) ([]byte, error) {
	return s.e.GetEndorseTx(ctx, key.UniqueKey())
}

func (s *endorseTxStore) ExistsEndorseTx(ctx context.Context, key fdriver.Key) (bool, error) {
	return s.e.ExistsEndorseTx(ctx, key.UniqueKey())
}

func (s *endorseTxStore) PutEndorseTx(ctx context.Context, key fdriver.Key, etx []byte) error {
	return s.e.PutEndorseTx(ctx, key.UniqueKey(), etx)
}
