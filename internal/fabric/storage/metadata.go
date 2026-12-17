/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewMetadataStore constructs the transient-map store keyed by Key, using the
// persistence configured under "fsc.metadata.persistence" and resolved through d and opened under ctx.
func NewMetadataStore(ctx context.Context, cp vstore.Config, d multiplexed.Driver, params ...string) (*metadataStore, error) {
	s, err := openKeyDataStore(ctx, cp, "fsc.metadata.persistence", d.NewMetadata, params...)
	if err != nil {
		return nil, err
	}
	return &metadataStore{s}, nil
}

type metadataStore struct{ keyDataStore }

func (s *metadataStore) GetMetadata(ctx context.Context, key Key) (driver.TransientMap, error) {
	var m driver.TransientMap
	data, err := s.get(ctx, key)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	return m, nil
}

func (s *metadataStore) ExistMetadata(ctx context.Context, key Key) (bool, error) {
	return s.exists(ctx, key)
}

func (s *metadataStore) PutMetadata(ctx context.Context, key Key, m driver.TransientMap) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.put(ctx, key, data)
}
