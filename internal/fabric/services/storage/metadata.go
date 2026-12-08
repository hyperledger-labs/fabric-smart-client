/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"encoding/json"

	fdbdriver "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
)

// NewMetadataStore constructs the transient-map store keyed by fdriver.Key, using the
// persistence configured under "fsc.metadata.persistence" and resolved through d and opened under ctx.
func NewMetadataStore(ctx context.Context, cp driver.Config, d multiplexed.Driver, params ...string) (*metadataStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.metadata.persistence")
	if err != nil {
		return nil, err
	}
	m, err := d.NewMetadata(ctx, name, params...)
	if err != nil {
		return nil, err
	}
	return &metadataStore{m: m}, nil
}

type metadataStore struct {
	m fdbdriver.MetadataStore
}

func (s *metadataStore) GetMetadata(ctx context.Context, key fdriver.Key) (fdriver.TransientMap, error) {
	var m fdriver.TransientMap
	data, err := s.m.GetMetadata(ctx, key.UniqueKey())
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	return m, nil
}

func (s *metadataStore) ExistMetadata(ctx context.Context, key fdriver.Key) (bool, error) {
	return s.m.ExistMetadata(ctx, key.UniqueKey())
}

func (s *metadataStore) PutMetadata(ctx context.Context, key fdriver.Key, m fdriver.TransientMap) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.m.PutMetadata(ctx, key.UniqueKey(), data)
}
