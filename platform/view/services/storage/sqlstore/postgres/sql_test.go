/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore"
	ipostgres "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/storage/sqlstore/sqlstoretest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/drivertest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
)

func TestMain(m *testing.M) { os.Exit(postgrestest.RunTests(m)) }

// setupDB returns the data source of a new, empty database on the package's shared
// Postgres container, dropped when tb finishes.
func setupDB(tb testing.TB) string {
	tb.Helper()
	return postgrestest.NewTestDB(tb)
}

func TestPostgres(t *testing.T) {
	t.Parallel()
	pgConnStr := setupDB(t)
	t.Log("postgres ready")

	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource: pgConnStr,
	}))
	sqlstoretest.TestCases(t, func(string) (driver.KeyValueStore, error) {
		return NewPersistence(t.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	}, func(p driver.KeyValueStore) *isqlstore.KeyValueStore {
		return p.(*ipostgres.KeyValueStore).KeyValueStore
	})
	t.Run("DBMonitor", func(t *testing.T) {
		t.Parallel()
		testDBMonitorExportsMetrics(t, pgConnStr)
	})
}

func setupDBWithTLS(tb testing.TB) (pgConnStr, caPath string) {
	tb.Helper()

	cfg := postgrestest.ConfigFromEnv()
	caPath, err := postgrestest.EnableTLS(cfg, tb.TempDir())
	require.NoError(tb, err)

	terminate, pgConnStr, err := postgrestest.StartPostgres(tb.Context(), cfg, &testLogger{tb})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(terminate)

	return pgConnStr, caPath
}

func TestPostgresWithTLS(t *testing.T) {
	t.Parallel()
	pgConnStr, caPath := setupDBWithTLS(t)
	t.Log("postgres with TLS ready")

	cp := NewConfigReader(drivertest.MockConfig(Config{
		DataSource: pgConnStr,
		TLSConfig: &TLSConfig{
			Enabled:      true,
			SSLMode:      "verify-ca",
			RootCertPath: caPath,
		},
	}))
	sqlstoretest.TestCases(t, func(string) (driver.KeyValueStore, error) {
		return NewPersistence(t.Context(), cp, NewDBProvider(), "", ipostgres.NewKeyValueStore)
	}, func(p driver.KeyValueStore) *isqlstore.KeyValueStore {
		return p.(*ipostgres.KeyValueStore).KeyValueStore
	})
}

type testLogger struct {
	testing.TB
}

func (l *testLogger) Debugf(format string, args ...any) {
	l.Logf("[DEBUG] "+format, args...)
}

func (l *testLogger) Errorf(format string, args ...any) {
	l.Logf("[ERROR] "+format, args...)
}
