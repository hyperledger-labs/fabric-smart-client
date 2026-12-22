/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/storagetest"
)

// freePort returns a local TCP port that nothing listens on.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	require.NoError(t, l.Close())
	return port
}

func TestOpen_FailsAfterTimeout(t *testing.T) {
	t.Parallel()
	dsn := "postgres://u:secret@127.0.0.1:" + freePort(t) + "/db?sslmode=disable"

	start := time.Now()
	_, err := Open(t.Context(), Opts{DataSource: dsn, StartupConnectTimeout: time.Second})
	elapsed := time.Since(start)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, elapsed, 2*time.Second)
	assert.GreaterOrEqual(t, elapsed, time.Second, "Open must keep retrying until the timeout")
	assert.Contains(t, err.Error(), dataSourceLabel(dsn))
	assert.NotContains(t, err.Error(), "secret")
	assert.NotContains(t, err.Error(), dsn)
}

// A cancelled context fails the store constructor at once, instead of retrying
// the ping for the startup timeout.
func TestNewPersistence_CancelledContext(t *testing.T) {
	t.Parallel()
	dsn := "postgres://u:secret@127.0.0.1:" + freePort(t) + "/db?sslmode=disable"
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: dsn}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	start := time.Now()
	_, err := NewPersistence(ctx, cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)

	require.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestOpen_WaitsForDatabasePostgres(t *testing.T) {
	t.Parallel()
	cfg := postgrestest.ConfigFromEnv()
	cfg.Port = freePort(t)

	started := make(chan error, 1)
	go func() {
		time.Sleep(3 * time.Second)
		terminate, _, err := postgrestest.StartPostgres(t.Context(), cfg, nil)
		if err == nil {
			t.Cleanup(terminate)
		}
		started <- err
	}()

	// Generous timeout: the container may take a while to become healthy on a loaded runner.
	dbs, err := Open(t.Context(), Opts{DataSource: cfg.DataSource(), StartupConnectTimeout: 2 * time.Minute})
	require.NoError(t, <-started)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dbs.WriteDB.Close() })
	require.NoError(t, dbs.WriteDB.PingContext(t.Context()))
}

func TestConfigOpts_CarriesStartupConnectTimeout(t *testing.T) {
	t.Parallel()
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: "host=h dbname=db", StartupConnectTimeout: 2 * time.Second}))

	o, err := cp.GetOpts("")
	require.NoError(t, err)
	assert.Equal(t, 2*time.Second, o.Opts().StartupConnectTimeout)
}

// TestConfigOpts_TableNameParams checks that Opts names the tables after its params.
func TestConfigOpts_TableNameParams(t *testing.T) {
	t.Parallel()
	cp := NewConfigReader(storagetest.Persistences(Config{DataSource: "host=h dbname=db"}))

	o, err := cp.GetOpts("")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, o.Opts("a", "b").TableNameParams)
	assert.Nil(t, o.Opts().TableNameParams)
}
