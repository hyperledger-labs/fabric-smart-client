/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// mockMetadataStore is an in-memory implementation of driver2.MetadataStore for testing.
type mockMetadataStore struct {
	data map[string][]byte
	err  error
}

func (m *mockMetadataStore) GetData(_ context.Context, key string) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data[key], nil
}

func (m *mockMetadataStore) ExistData(_ context.Context, key string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	_, ok := m.data[key]
	return ok, nil
}

func (m *mockMetadataStore) PutData(_ context.Context, key string, data []byte) error {
	if m.err != nil {
		return m.err
	}
	m.data[key] = data
	return nil
}

func newMetadataTestStore() *metadataStore {
	return &metadataStore{keyDataStore{s: &mockMetadataStore{data: make(map[string][]byte)}}}
}

func TestMetadataPutAndGet(t *testing.T) {
	t.Parallel()
	s := newMetadataTestStore()
	ctx := context.Background()
	key := Key{TxID: "tx1"}
	meta := driver.TransientMap{"alice": []byte("42")}

	require.NoError(t, s.PutMetadata(ctx, key, meta))

	got, err := s.GetMetadata(ctx, key)
	require.NoError(t, err)
	require.Equal(t, meta, got)
}

func TestMetadataExistsFalseBeforePut(t *testing.T) {
	t.Parallel()
	s := newMetadataTestStore()
	exists, err := s.ExistMetadata(context.Background(), Key{TxID: "missing"})
	require.NoError(t, err)
	require.False(t, exists)
}

func TestMetadataExistsTrueAfterPut(t *testing.T) {
	t.Parallel()
	s := newMetadataTestStore()
	ctx := context.Background()
	key := Key{TxID: "tx2"}
	require.NoError(t, s.PutMetadata(ctx, key, driver.TransientMap{"bob": nil}))
	exists, err := s.ExistMetadata(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)
}

func TestMetadataJSONRoundTrip(t *testing.T) {
	t.Parallel()
	s := newMetadataTestStore()
	ctx := context.Background()
	key := Key{TxID: "tx3"}
	meta := driver.TransientMap{"charlie": []byte("99")}

	require.NoError(t, s.PutMetadata(ctx, key, meta))

	// verify raw bytes are valid JSON
	raw := s.s.(*mockMetadataStore).data[key.UniqueKey()]
	var decoded driver.TransientMap
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, meta, decoded)
}

func TestMetadataPropagatesErrors(t *testing.T) {
	t.Parallel()
	dbErr := errors.New("db error")
	s := &metadataStore{keyDataStore{s: &mockMetadataStore{data: make(map[string][]byte), err: dbErr}}}
	ctx := context.Background()
	require.ErrorIs(t, s.PutMetadata(ctx, Key{TxID: "tx1"}, driver.TransientMap{}), dbErr)
	_, err := s.GetMetadata(ctx, Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
	_, err = s.ExistMetadata(ctx, Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
}

func TestNewMetadataStoreMemory(t *testing.T) {
	t.Parallel()
	cp := storagetest.MockTypeConfig(memory.Persistence, struct{}{})
	d := multiplexed.NewDriver(cp, memory.NewNamedDriver(sqlite.NewDBProvider()))
	store, err := NewMetadataStore(t.Context(), cp, d)
	require.NoError(t, err)
	require.NotNil(t, store)
}
