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

// mockEndorseTxStore is an in-memory implementation of driver2.EndorseTxStore for testing.
type mockEndorseTxStore struct {
	data map[string][]byte
	err  error
}

func (m *mockEndorseTxStore) GetEndorseTx(_ context.Context, key string) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data[key], nil
}

func (m *mockEndorseTxStore) ExistsEndorseTx(_ context.Context, key string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	_, ok := m.data[key]
	return ok, nil
}

func (m *mockEndorseTxStore) PutEndorseTx(_ context.Context, key string, etx []byte) error {
	if m.err != nil {
		return m.err
	}
	m.data[key] = etx
	return nil
}

func newEndorseTxTestStore() *endorseTxStore {
	return &endorseTxStore{e: &mockEndorseTxStore{data: make(map[string][]byte)}}
}

func TestEndorseTxPutAndGet(t *testing.T) {
	t.Parallel()
	s := newEndorseTxTestStore()
	ctx := context.Background()
	key := fdriver.Key{TxID: "tx1"}
	payload := []byte("endorsement-data")

	require.NoError(t, s.PutEndorseTx(ctx, key, payload))

	got, err := s.GetEndorseTx(ctx, key)
	require.NoError(t, err)
	require.Equal(t, payload, got)
}

func TestEndorseTxExistsFalseBeforePut(t *testing.T) {
	t.Parallel()
	s := newEndorseTxTestStore()
	exists, err := s.ExistsEndorseTx(context.Background(), fdriver.Key{TxID: "missing"})
	require.NoError(t, err)
	require.False(t, exists)
}

func TestEndorseTxExistsTrueAfterPut(t *testing.T) {
	t.Parallel()
	s := newEndorseTxTestStore()
	ctx := context.Background()
	key := fdriver.Key{TxID: "tx2"}
	require.NoError(t, s.PutEndorseTx(ctx, key, []byte("data")))
	exists, err := s.ExistsEndorseTx(ctx, key)
	require.NoError(t, err)
	require.True(t, exists)
}

func TestEndorseTxUniqueKeyRouting(t *testing.T) {
	t.Parallel()
	s := newEndorseTxTestStore()
	ctx := context.Background()
	require.NoError(t, s.PutEndorseTx(ctx, fdriver.Key{TxID: "a"}, []byte("aaa")))
	require.NoError(t, s.PutEndorseTx(ctx, fdriver.Key{TxID: "b"}, []byte("bbb")))
	gotA, err := s.GetEndorseTx(ctx, fdriver.Key{TxID: "a"})
	require.NoError(t, err)
	require.Equal(t, []byte("aaa"), gotA)
	gotB, err := s.GetEndorseTx(ctx, fdriver.Key{TxID: "b"})
	require.NoError(t, err)
	require.Equal(t, []byte("bbb"), gotB)
}

func TestEndorseTxPropagatesErrors(t *testing.T) {
	t.Parallel()
	dbErr := errors.New("db error")
	s := &endorseTxStore{e: &mockEndorseTxStore{data: make(map[string][]byte), err: dbErr}}
	ctx := context.Background()
	require.ErrorIs(t, s.PutEndorseTx(ctx, fdriver.Key{TxID: "tx1"}, []byte("data")), dbErr)
	_, err := s.GetEndorseTx(ctx, fdriver.Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
	_, err = s.ExistsEndorseTx(ctx, fdriver.Key{TxID: "tx1"})
	require.ErrorIs(t, err, dbErr)
}

func TestNewEndorseTxStoreMemory(t *testing.T) {
	t.Parallel()
	cp := drivertesting.MockTypeConfig(mem.Persistence, struct{}{})
	d := multiplexed.NewDriver(cp, mem.NewNamedDriver(sqlite.NewDbProvider()))
	store, err := NewEndorseTxStore(t.Context(), cp, d)
	require.NoError(t, err)
	require.NotNil(t, store)
}
