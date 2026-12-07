/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	fsqlcommon "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/sql/common"
	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

// badConnConnector opens connections whose statements fail with
// driver.ErrBadConn, as pgx's stdlib adapter reports a connection it has
// closed. With waitForCtx, a statement first waits until its context ends, as
// one does that a query timeout interrupts.
type badConnConnector struct{ waitForCtx bool }

func (c badConnConnector) Connect(context.Context) (sqldriver.Conn, error) { return badConn(c), nil }
func (c badConnConnector) Driver() sqldriver.Driver                        { return c }
func (c badConnConnector) Open(string) (sqldriver.Conn, error)             { return badConn(c), nil }

type badConn badConnConnector

func (badConn) Prepare(string) (sqldriver.Stmt, error) { return nil, sqldriver.ErrSkip }
func (badConn) Close() error                           { return nil }
func (badConn) Begin() (sqldriver.Tx, error)           { return badConnTx{}, nil }
func (badConn) BeginTx(context.Context, sqldriver.TxOptions) (sqldriver.Tx, error) {
	return badConnTx{}, nil
}

func (c badConn) ExecContext(ctx context.Context, _ string, _ []sqldriver.NamedValue) (sqldriver.Result, error) {
	if c.waitForCtx {
		<-ctx.Done()
	}
	return nil, sqldriver.ErrBadConn
}

type badConnTx struct{}

func (badConnTx) Commit() error   { return nil }
func (badConnTx) Rollback() error { return nil }

func newBadConnVaultStore(t *testing.T, waitForCtx bool, timeout time.Duration) *VaultStore {
	t.Helper()
	db := sql.OpenDB(badConnConnector{waitForCtx: waitForCtx})
	t.Cleanup(func() { _ = db.Close() })
	return buildVaultStore(db, db, fsqlcommon.VaultTables{StateTable: "state", StatusTable: "status"}, common.QueryTimeout(timeout))
}

// A statement that the query timeout ends can fail with driver.ErrBadConn
// instead of the context's error. Store reports the expiry, not a lost
// connection, so the committer counts the attempt against its retries.
func TestVaultStoreStoreBadConnAfterQueryTimeout(t *testing.T) {
	t.Parallel()
	store := newBadConnVaultStore(t, true, 50*time.Millisecond)

	err := store.Store(t.Context(), driver.TxWrites{TxID: "tx1", Writes: driver.Writes{"ns": {"k": {Raw: []byte("v"), Version: []byte("1")}}}})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, dbdriver.ErrConnectionLost)
}

// Without an expired deadline, driver.ErrBadConn is still a lost connection.
func TestVaultStoreStoreBadConnIsConnectionLost(t *testing.T) {
	t.Parallel()
	store := newBadConnVaultStore(t, false, time.Minute)

	err := store.Store(t.Context(), driver.TxWrites{TxID: "tx1", Writes: driver.Writes{"ns": {"k": {Raw: []byte("v"), Version: []byte("1")}}}})
	require.ErrorIs(t, err, dbdriver.ErrConnectionLost)
	require.NotErrorIs(t, err, context.DeadlineExceeded)
}
