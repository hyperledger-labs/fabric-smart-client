/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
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

// A data source that does not parse fails Open at once, with an error that
// gives the pgx reason and carries no part of the data source.
func TestOpen_MalformedDataSource(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ dsn, reason string }{
		"syntax": {"host=db.internal user=alice password='s3cret dbname=db", "failed to parse as keyword/value"},
		// The wrapped url.Error quotes the URL.
		"url":  {"postgres://alice:s3cret@db.internal:5432/db?%zz", "failed to parse as URL"},
		"port": {"host=db.internal user=alice password=s3cret port=abc", "invalid port"},
		// pgx validates this key, pgconn passes it on as a runtime parameter.
		"pgx setting": {"host=db.internal user=alice password=s3cret default_query_exec_mode=bogus", "invalid default_query_exec_mode"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			_, err := Open(t.Context(), Opts{DataSource: tc.dsn, StartupConnectTimeout: 5 * time.Second})

			require.Error(t, err)
			assert.Less(t, time.Since(start), time.Second, "a parse error must not be retried")
			assert.Equal(t, "can't parse the postgres data source: "+tc.reason, err.Error())
		})
	}
}

// A file the data source names that cannot be read is retried for the startup
// timeout, and the error names the file and no other part of the data source.
func TestOpen_UnreadableFileInDataSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert, key := generateSelfSignedCert(t, dir)
	missing := filepath.Join(dir, "missing.pem")
	base := "host=db.internal user=alice password=s3cret sslmode=verify-full "
	for name, dsn := range map[string]string{
		"sslrootcert": base + "sslrootcert=" + missing,
		"sslcert":     base + "sslcert=" + missing + " sslkey=" + key,
		"sslkey":      base + "sslcert=" + cert + " sslkey=" + missing,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			_, err := Open(t.Context(), Opts{DataSource: dsn, StartupConnectTimeout: 500 * time.Millisecond})

			require.ErrorIs(t, err, fs.ErrNotExist)
			assert.GreaterOrEqual(t, time.Since(start), 500*time.Millisecond, "a missing file must be retried")
			assert.Contains(t, err.Error(), missing)
			for _, part := range []string{"db.internal", "alice", "s3cret"} {
				assert.NotContains(t, err.Error(), part)
			}
		})
	}
}

// A file the data source names that appears during the startup timeout lets
// Open go on to ping the database.
func TestOpen_FileAppearsDuringStartup(t *testing.T) {
	t.Parallel()
	ca, _ := generateSelfSignedCert(t, t.TempDir())
	pem, err := os.ReadFile(ca)
	require.NoError(t, err)
	late := filepath.Join(t.TempDir(), "ca.pem")
	dsn := "host=127.0.0.1 port=" + freePort(t) + " sslmode=verify-full sslrootcert=" + late
	time.AfterFunc(300*time.Millisecond, func() { _ = os.WriteFile(late, pem, 0o600) })

	_, err = Open(t.Context(), Opts{DataSource: dsn, StartupConnectTimeout: 3 * time.Second})

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, fs.ErrNotExist, "Open must ping once the file exists")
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
