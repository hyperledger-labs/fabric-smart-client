/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package memory

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// Fakes for error injection testing

type fakeDBProvider struct {
	err error
}

func (f *fakeDBProvider) Get(ctx context.Context, _ sqlite.Opts) (*sqlstore.RWDB, error) {
	if f.err != nil {
		return nil, f.err
	}
	return sqlite.NewDBProvider().Get(ctx, Opts())
}

type fakePersistence struct {
	createSchemaErr error
}

func (f *fakePersistence) CreateSchema(context.Context) error {
	return f.createSchemaErr
}

func (*fakePersistence) Close() error {
	return nil
}

var _ sqlstore.DBObject = (*fakePersistence)(nil)

func TestNewNamedDriver(t *testing.T) {
	t.Parallel()

	dbProvider := sqlite.NewDBProvider()
	namedDriver := NewNamedDriver(dbProvider)

	require.Equal(t, Persistence, namedDriver.Name)
	require.NotNil(t, namedDriver.Driver)
	require.IsType(t, &Driver{}, namedDriver.Driver)
}

func TestNewDriver(t *testing.T) {
	t.Parallel()

	d := NewDriver()

	require.NotNil(t, d)
	require.NotNil(t, d.dbProvider)
}

func TestDriverWithDBProvider(t *testing.T) {
	t.Parallel()

	dbProvider := sqlite.NewDBProvider()
	d := &Driver{dbProvider: dbProvider}

	require.NotNil(t, d)
	require.Equal(t, dbProvider, d.dbProvider)
}

// TestDriver runs the storage driver suite against NewDriver.
func TestDriver(t *testing.T) {
	t.Parallel()

	storagetest.Run(t, func(*testing.T) driver.Driver { return NewDriver() })
}

func TestDriver_NewKVS(t *testing.T) {
	t.Parallel()

	t.Run("error from dbProvider", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("db provider error")
		fakeProvider := &fakeDBProvider{err: expectedErr}
		d := &Driver{dbProvider: fakeProvider}

		kvs, err := d.NewKVS(t.Context(), driver.StoreSpec{Persistence: "test"})

		require.Error(t, err)
		require.Nil(t, kvs)
		require.Contains(t, err.Error(), "error opening db")
	})

	// A "_" in a scope part would make {"a_b"} and {"a", "b"} the same table, so the open fails
	// and names the part.
	t.Run("scope part with an underscore", func(t *testing.T) {
		t.Parallel()

		kvs, err := NewDriver().NewKVS(t.Context(), driver.StoreSpec{Scope: []string{"a_b"}})

		require.ErrorContains(t, err, "scope part [a_b] contains '_'")
		require.Nil(t, kvs)
	})
}

func TestDriver_NewBinding(t *testing.T) {
	t.Parallel()

	t.Run("error from dbProvider", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("db provider error")
		fakeProvider := &fakeDBProvider{err: expectedErr}
		d := &Driver{dbProvider: fakeProvider}

		bs, err := d.NewBinding(t.Context(), driver.StoreSpec{Persistence: "test"})

		require.Error(t, err)
		require.Nil(t, bs)
		require.Contains(t, err.Error(), "error opening db")
	})
}

func TestDriver_NewSignerInfo(t *testing.T) {
	t.Parallel()

	t.Run("error from dbProvider", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("db provider error")
		fakeProvider := &fakeDBProvider{err: expectedErr}
		d := &Driver{dbProvider: fakeProvider}

		sis, err := d.NewSignerInfo(t.Context(), driver.StoreSpec{Persistence: "test"})

		require.Error(t, err)
		require.Nil(t, sis)
		require.Contains(t, err.Error(), "error opening db")
	})
}

func TestDriver_NewAuditInfo(t *testing.T) {
	t.Parallel()

	t.Run("error from dbProvider", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("db provider error")
		fakeProvider := &fakeDBProvider{err: expectedErr}
		d := &Driver{dbProvider: fakeProvider}

		ais, err := d.NewAuditInfo(t.Context(), driver.StoreSpec{Persistence: "test"})

		require.Error(t, err)
		require.Nil(t, ais)
		require.Contains(t, err.Error(), "error opening db")
	})
}

func TestNewPersistence_ConstructorError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("constructor error")
	fakeProvider := &fakeDBProvider{}
	failingConstructor := func(*sqlstore.RWDB, sqlstore.TableName) (*fakePersistence, error) {
		return nil, expectedErr
	}

	result, err := newPersistence(t.Context(), fakeProvider, failingConstructor)

	require.Error(t, err)
	require.Nil(t, result)
	require.Equal(t, expectedErr, err)
}

func TestNewPersistence_CreateSchemaError(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("create schema error")
	fakeProvider := &fakeDBProvider{}
	failingConstructor := func(*sqlstore.RWDB, sqlstore.TableName) (*fakePersistence, error) {
		return &fakePersistence{createSchemaErr: expectedErr}, nil
	}

	result, err := newPersistence(t.Context(), fakeProvider, failingConstructor)

	require.Error(t, err)
	require.Nil(t, result)
	require.Equal(t, expectedErr, err)
}

func TestPersistenceConstant(t *testing.T) {
	t.Parallel()

	require.Equal(t, "memory", string(Persistence))
}
