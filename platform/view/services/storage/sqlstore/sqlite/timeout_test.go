/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	isqlite "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/drivertest"
)

// TestKVSQueryTimeoutIsPerPersistence checks that queryTimeout reaches a store built
// through NewPersistence, and only the store of its own persistence: two
// persistences on one data source share the pools, not the timeout.
func TestKVSQueryTimeoutIsPerPersistence(t *testing.T) {
	t.Parallel()

	// The unbounded store waits busyTimeout for the lock on every attempt, the first and
	// maxBusyRetries more, so a short busy wait keeps the test quick; it only has to be
	// clearly longer than the bounded store's timeout.
	const busyTimeout = 400 * time.Millisecond
	file := filepath.Join(t.TempDir(), "kvs.sqlite")
	ds := fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)", file, busyTimeout.Milliseconds())
	provider := NewDBProvider()
	open := func(timeout time.Duration) driver.KeyValueStore {
		cp := NewConfigReader(drivertest.MockConfig(Config{DataSource: ds, QueryTimeout: timeout}))
		store, err := NewPersistence(t.Context(), cp, provider, "", isqlite.NewKeyValueStore)
		require.NoError(t, err)
		return store
	}
	bounded := open(100 * time.Millisecond) // the smallest queryTimeout the configuration accepts
	unbounded := open(0)
	defer func() { _ = unbounded.Close() }()
	require.NoError(t, unbounded.SetState(t.Context(), "ns", "k", []byte("v")))

	// Another process holds the write lock longer than busyTimeout lets the unbounded
	// store wait.
	holder, err := sql.Open("sqlite", "file:"+file+"?_pragma=journal_mode(WAL)")
	require.NoError(t, err)
	defer func() { _ = holder.Close() }()
	tx, err := holder.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec("DELETE FROM fsc_kvs WHERE 0")
	require.NoError(t, err)

	start := time.Now()
	require.ErrorIs(t, bounded.SetState(context.Background(), "ns", "k", []byte("w")), context.DeadlineExceeded)
	require.Less(t, time.Since(start), busyTimeout, "the bounded store gives up before SQLite's busy wait ends")
	require.ErrorIs(t, unbounded.SetState(context.Background(), "ns", "k", []byte("w")), driver.ErrBusy)
}
