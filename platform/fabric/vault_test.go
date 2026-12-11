/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestTransientMap(t *testing.T) {
	t.Parallel()

	tm := make(TransientMap)

	require.True(t, tm.IsEmpty())

	require.NoError(t, tm.Set("k1", []byte("v1")))
	require.False(t, tm.IsEmpty())
	require.True(t, tm.Exists("k1"))
	require.Equal(t, []byte("v1"), tm.Get("k1"))

	require.NoError(t, tm.SetState("k2", map[string]string{"a": "b"}))

	var res map[string]string
	require.NoError(t, tm.GetState("k2", &res))
	require.Equal(t, "b", res["a"])

	require.ErrorContains(t, tm.GetState("k3", &res), "does not exists")

	require.NoError(t, tm.Set("k4", []byte("")))
	require.ErrorContains(t, tm.GetState("k4", &res), "is empty")

	// Invalid json: channels cannot be marshalled
	require.ErrorContains(t, tm.SetState("k5", make(chan int)), "unsupported type")
}

func TestRWSet(t *testing.T) {
	t.Parallel()

	mrws := &fdrivermock.RWSet{}
	rws := NewRWSet(mrws)

	mrws.EqualsReturns(nil)
	other := NewRWSet(mrws)
	require.NoError(t, rws.Equals(other, "ns1"))

	require.EqualError(t, rws.Equals("not an rwset"), "expected instance of *RWSet, got [string]")
}

type mockEnvSvc struct {
	driver.EnvelopeService
	count     int
	existsErr error
}

func (m *mockEnvSvc) StoreEnvelope(_ context.Context, _ string, _ []byte) error {
	m.count++
	return nil
}

func (m *mockEnvSvc) Exists(_ context.Context, _ string) (bool, error) {
	return m.existsErr == nil, m.existsErr
}

type mockTxSvc struct {
	driver.EndorserTransactionService
	count int
}

func (m *mockTxSvc) StoreTransaction(_ context.Context, _ string, _ []byte) error {
	m.count++
	return nil
}

type mockMetaSvc struct {
	driver.MetadataService
	count         int
	existsReturns bool
}

func (m *mockMetaSvc) StoreTransient(_ context.Context, _ string, _ driver.TransientMap) error {
	m.count++
	return nil
}

func (m *mockMetaSvc) Exists(_ context.Context, _ string) bool {
	return m.existsReturns
}

func (*mockMetaSvc) LoadTransient(_ context.Context, _ string) (driver.TransientMap, error) {
	return nil, nil
}

func TestVault(t *testing.T) {
	t.Parallel()

	mockCh := &fdrivermock.Channel{}
	mockV := &fdrivermock.Vault{}
	mockCh.VaultReturns(mockV)

	mes := &mockEnvSvc{}
	mts := &mockTxSvc{}
	mms := &mockMetaSvc{}

	mockCh.EnvelopeServiceReturns(mes)
	mockCh.TransactionServiceReturns(mts)
	mockCh.MetadataServiceReturns(mms)

	vault := newVault(mockCh)

	ctx := t.Context()

	mockV.NewQueryExecutorReturns(nil, nil)
	_, err := vault.NewQueryExecutor(ctx)
	require.NoError(t, err)

	mockV.StatusReturns(driver.Valid, "dep", nil)
	code, dep, err := vault.Status(ctx, "tx1")
	require.NoError(t, err)
	require.Equal(t, driver.Valid, code)
	require.Equal(t, "dep", dep)

	mrws := &fdrivermock.RWSet{}
	mockV.NewRWSetReturns(mrws, nil)
	rws, err := vault.NewRWSet(ctx, "tx1")
	require.NoError(t, err)
	require.NotNil(t, rws)

	mockV.NewRWSetFromBytesReturns(mrws, nil)
	rws, err = vault.NewRWSetFromBytes(ctx, "tx1", []byte("rwset"))
	require.NoError(t, err)
	require.NotNil(t, rws)

	mockV.InspectRWSetReturns(mrws, nil)
	rws, err = vault.InspectRWSet(ctx, []byte("rwset"), "ns1")
	require.NoError(t, err)
	require.NotNil(t, rws)

	require.NoError(t, vault.StoreEnvelope(ctx, "tx1", []byte("env")))
	require.Equal(t, 1, mes.count)

	require.NoError(t, vault.StoreTransaction(ctx, "tx1", []byte("tx")))
	require.Equal(t, 1, mts.count)

	require.NoError(t, vault.StoreTransient(ctx, "tx1", make(TransientMap)))
	require.Equal(t, 1, mms.count)

	// error paths: the vault wrapper propagates the underlying store errors unchanged
	mockV.NewRWSetReturns(nil, errors.New("newrwset boom"))
	_, err = vault.NewRWSet(ctx, "tx1")
	require.ErrorContains(t, err, "newrwset boom")

	mockV.NewRWSetFromBytesReturns(nil, errors.New("frombytes boom"))
	_, err = vault.NewRWSetFromBytes(ctx, "tx1", []byte("rwset"))
	require.ErrorContains(t, err, "frombytes boom")

	mockV.InspectRWSetReturns(nil, errors.New("inspect boom"))
	_, err = vault.InspectRWSet(ctx, []byte("rwset"), "ns1")
	require.ErrorContains(t, err, "inspect boom")
}
