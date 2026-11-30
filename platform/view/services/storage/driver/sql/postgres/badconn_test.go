/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// badConnConnector opens connections whose queries return no rows and whose
// statements wait until their context ends, then fail with driver.ErrBadConn,
// as pgx's stdlib adapter reports a statement whose deadline expired before it
// was sent.
type badConnConnector struct{}

func (badConnConnector) Connect(context.Context) (sqldriver.Conn, error) { return badConn{}, nil }
func (c badConnConnector) Driver() sqldriver.Driver                      { return c }
func (badConnConnector) Open(string) (sqldriver.Conn, error)             { return badConn{}, nil }

type badConn struct{}

func (badConn) Prepare(string) (sqldriver.Stmt, error) { return nil, sqldriver.ErrSkip }
func (badConn) Close() error                           { return nil }
func (badConn) Begin() (sqldriver.Tx, error)           { return badConnTx{}, nil }
func (badConn) BeginTx(context.Context, sqldriver.TxOptions) (sqldriver.Tx, error) {
	return badConnTx{}, nil
}

func (badConn) QueryContext(context.Context, string, []sqldriver.NamedValue) (sqldriver.Rows, error) {
	return noRows{}, nil
}

func (badConn) ExecContext(ctx context.Context, _ string, _ []sqldriver.NamedValue) (sqldriver.Result, error) {
	<-ctx.Done()
	return nil, sqldriver.ErrBadConn
}

type badConnTx struct{}

func (badConnTx) Commit() error   { return nil }
func (badConnTx) Rollback() error { return nil }

type noRows struct{}

func (noRows) Columns() []string            { return []string{"long_term_id"} }
func (noRows) Close() error                 { return nil }
func (noRows) Next([]sqldriver.Value) error { return io.EOF }

// A statement of ReplaceBinding that the query timeout ends can fail with
// driver.ErrBadConn instead of the context's error. ReplaceBinding reports the
// expiry, not a lost connection.
func TestReplaceBindingBadConnAfterQueryTimeout(t *testing.T) {
	t.Parallel()
	db := sql.OpenDB(badConnConnector{})
	t.Cleanup(func() { _ = db.Close() })
	store := buildBindingStore(db, db, "binding", sqlcommon.QueryTimeout(100*time.Millisecond))

	err := store.ReplaceBinding(t.Context(), view.Identity("long-term"), view.Identity("ephemeral"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, driver.ErrConnectionLost)
}
