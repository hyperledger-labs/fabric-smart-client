/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	mem "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	drivertesting "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common/testing"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/sqlite"
)

// mockEnvelopeStore is an in-memory implementation of driver2.EnvelopeStore for testing.
type mockEnvelopeStore struct {
	data map[string][]byte
	err  error
}

func (m *mockEnvelopeStore) GetEnvelope(_ context.Context, key string) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data[key], nil
}

func (m *mockEnvelopeStore) ExistsEnvelope(_ context.Context, key string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	_, ok := m.data[key]
	return ok, nil
}

func (m *mockEnvelopeStore) PutEnvelope(_ context.Context, key string, etx []byte) error {
	if m.err != nil {
		return m.err
	}
	m.data[key] = etx
	return nil
}

func newEnvelopeTestStore() *envelopeStore {
	return &envelopeStore{e: &mockEnvelopeStore{data: make(map[string][]byte)}}
}

func TestEnvelopePutAndGet(t *testing.T) {
	t.Parallel()
	s := newEnvelopeTestStore()
	ctx := context.Background()
	key := fdriver.Key{TxID: "tx1"}
	payload := []byte("envelope-bytes")
	require.NoError(t, s.PutEnvelope(ctx, key, payload))
	got, err := s.GetEnvelope(ctx, key)
	require.NoError(t, err)
	require.Equal(t, payload, got)
}

func TestEnvelopeExistsFalseBeforePut(t *testing.T) {
	t.Parallel()
	s := newEnvelopeTestStore()
	exists, err := s.ExistsEnvelope(context.Background(), fdriver.Key{TxID: "missing"})
	require.NoError(t, err)
	require.False(t, exists)
}

func TestEnvelopeExistsTrueAfterPut(t *testing.T) {
	t.Parallel()
	s := newEnvelopeTestStore()
	ctx := context.Background()
	key := fdriver.Key{TxID: "tx2"}
	require.NoError(t, s.PutEnvelope(ctx, key, []byte("data")))
	exists, err := s.ExistsEnvelope(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)
}

func TestEnvelopeUniqueKeyRouting(t *testing.T) {
	t.Parallel()
	s := newEnvelopeTestStore()
	ctx := context.Background()
	require.NoError(t, s.PutEnvelope(ctx, fdriver.Key{TxID: "a"}, []byte("aaa")))
	require.NoError(t, s.PutEnvelope(ctx, fdriver.Key{TxID: "b"}, []byte("bbb")))
	gotA, err := s.GetEnvelope(ctx, fdriver.Key{TxID: "a"})
	require.NoError(t, err)
	require.Equal(t, []byte("aaa"), gotA)
	gotB, err := s.GetEnvelope(ctx, fdriver.Key{TxID: "b"})
	require.NoError(t, err)
	require.Equal(t, []byte("bbb"), gotB)
}

func TestEnvelopePropagatesErrors(t *testing.T) {
	t.Parallel()
	dbErr := errors.New("db error")
	s := &envelopeStore{e: &mockEnvelopeStore{data: make(map[string][]byte), err: dbErr}}
	ctx := context.Background()
	require.ErrorIs(t, s.PutEnvelope(ctx, fdriver.Key{TxID: "tx1"}, []byte("data")), dbErr)
	_, err := s.GetEnvelope(ctx, fdriver.Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
	_, err = s.ExistsEnvelope(ctx, fdriver.Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
}

func TestNewEnvelopeStoreMemory(t *testing.T) {
	t.Parallel()
	cp := drivertesting.MockTypeConfig(mem.Persistence, struct{}{})
	d := multiplexed.NewDriver(cp, mem.NewNamedDriver(sqlite.NewDbProvider()))
	store, err := NewEnvelopeStore(t.Context(), cp, d)
	require.NoError(t, err)
	require.NotNil(t, store)
}
