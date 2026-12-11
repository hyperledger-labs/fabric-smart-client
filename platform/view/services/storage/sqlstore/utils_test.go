/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore_test

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

// TestIteratorReturnsRowError checks that an error raised while reading rows,
// such as a connection lost mid-result, is returned by Next instead of ending
// the iteration as if the result set were complete.
func TestIteratorReturnsRowError(t *testing.T) {
	t.Parallel()

	db, sqlMock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	readErr := errors.New("connection reset by peer")
	sqlMock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"v"}).AddRow("a").AddRow("b").RowError(1, readErr))

	rows, err := db.QueryContext(t.Context(), "SELECT v FROM t")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	it := sqlstore.NewIterator(rows, func(v *string) error { return rows.Scan(v) })

	v, err := it.Next()
	require.NoError(t, err)
	require.Equal(t, "a", *v)

	v, err = it.Next()
	require.ErrorIs(t, err, readErr)
	require.Nil(t, v)
}

// TestWrappedIteratorWrapsErrors checks that NewWrappedIteratorWithCancel passes row-read
// and scan errors through the SQLErrorWrapper, so callers can match the storage
// driver sentinels.
func TestWrappedIteratorWrapsErrors(t *testing.T) {
	t.Parallel()

	readErr := errors.New("connection reset by peer")
	scanErr := errors.New("bad column")
	wrapper := &mock.SQLErrorWrapper{}
	wrapper.WrapErrorStub = func(err error) error { return errors.Wrap(driver.ErrConnectionLost, err.Error()) }

	db, sqlMock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	sqlMock.ExpectQuery("SELECT").WillReturnRows(
		sqlmock.NewRows([]string{"v"}).AddRow("a").AddRow("b").RowError(1, readErr))

	rows, err := db.QueryContext(t.Context(), "SELECT v FROM t")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	first := true
	it := sqlstore.NewWrappedIteratorWithCancel(rows, func(v *string) error {
		if first {
			first = false
			return scanErr
		}
		return rows.Scan(v)
	}, wrapper, func() {})

	_, err = it.Next()
	require.ErrorIs(t, err, driver.ErrConnectionLost)
	require.ErrorContains(t, err, scanErr.Error())

	v, err := it.Next()
	require.ErrorIs(t, err, driver.ErrConnectionLost)
	require.ErrorContains(t, err, readErr.Error())
	require.Nil(t, v)
	require.Equal(t, 2, wrapper.WrapErrorCallCount())
}
