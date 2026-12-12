/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	prom "github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/connstatetest"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/prometheus"
)

func TestDataSourceLabel_StripsCredentials(t *testing.T) {
	t.Parallel()
	for _, dsn := range []string{
		"postgres://u:secret@h:5432/db",
		"host=h port=5432 user=u password=secret dbname=db",
	} {
		assert.Equal(t, "h:5432/db", dataSourceLabel(dsn), dsn)
	}
	assert.Equal(t, "unknown", dataSourceLabel("postgres://u:secret@h:notaport/db"))
}

func TestDataSourceUser(t *testing.T) {
	t.Parallel()
	for _, dsn := range []string{
		"postgres://u:secret@h:5432/db",
		"host=h port=5432 user=u password=secret dbname=db",
	} {
		assert.Equal(t, "u", dataSourceUser(dsn), dsn)
	}
	assert.Equal(t, "unknown", dataSourceUser("postgres://u:secret@h:notaport/db"))
}

func TestDataSourceLabel_ResolvesTLSRegisteredName(t *testing.T) {
	t.Parallel()

	name, err := RegisterTLSConnection("postgres://u:secret@h:5432/db", TLSConfig{Enabled: true, SSLMode: "require"})
	require.NoError(t, err)
	t.Cleanup(func() { stdlib.UnregisterConnConfig(name) })
	assert.Equal(t, "h:5432/db", dataSourceLabel(name))
}

const testLabel = "h:5432/db"

// newTestMetrics returns a database tracker recorded by rec, and a provider whose
// fsc_database_* gauges record into pool, keyed by metric name.
func newTestMetrics() (*connstate.Tracker, *connstatetest.Recorder, map[string]*vmock.Gauge, metrics.Provider) {
	m, rec := connstatetest.NewMetrics()
	pool := map[string]*vmock.Gauge{}
	p := &vmock.MetricsProvider{}
	p.NewGaugeCalls(func(o metrics.GaugeOpts) metrics.Gauge {
		g := &vmock.Gauge{}
		g.WithReturns(g)
		pool[o.Name] = g
		return g
	})
	return m.Tracker(connstate.Labels{Component: connstate.ComponentDatabase, Endpoint: testLabel}), rec, pool, p
}

// runMonitor runs monitorDB in a synctest bubble, one interval at a time on the fake
// clock, until all expected pings happened and at least minStates states were
// recorded, then cancels it and waits for it to return.
func runMonitor(t *testing.T, interval time.Duration, minStates int, setup func(sqlmock.Sqlmock)) (*connstatetest.Recorder, map[string]*vmock.Gauge) {
	t.Helper()
	tr, rec, pool, p := newTestMetrics()
	synctest.Test(t, func(t *testing.T) {
		db, m, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		setup(m)

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { monitorDB(ctx, db, testLabel, interval, tr, p); close(done) }()

		synctest.Wait()
		for i := 0; m.ExpectationsWereMet() != nil || len(rec.States(testLabel)) < minStates; i++ {
			require.Less(t, i, 100, "monitorDB did not reach the expected state, got %v", rec.States(testLabel))
			time.Sleep(interval)
			synctest.Wait()
		}
		cancel()
		// The ticker keeps the fake clock moving, so a monitor that ignores ctx would
		// never deadlock the bubble; bound the wait instead.
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("monitorDB did not return after cancel")
		}
	})
	return rec, pool
}

func TestDBMonitor_PingFailureReportsReconnecting(t *testing.T) {
	t.Parallel()
	rec, pool := runMonitor(t, 10*time.Millisecond, 3, func(m sqlmock.Sqlmock) {
		m.ExpectPing()
		m.ExpectPing().WillReturnError(errors.New("connection refused"))
		m.ExpectPing()
	})

	assert.Equal(t, []connstate.State{connstate.Connected, connstate.Reconnecting, connstate.Connected, connstate.Disconnected}, rec.States(testLabel))
	for _, name := range []string{"open_connections", "in_use", "idle", "wait_count", "wait_duration_seconds"} {
		require.Contains(t, pool, name)
		assert.Equal(t, []string{"data_source", testLabel}, pool[name].WithArgsForCall(0), name)
		assert.Positive(t, pool[name].SetCallCount(), name)
	}
}

func TestDBMonitor_StopsOnContextCancel(t *testing.T) {
	t.Parallel()
	rec, _ := runMonitor(t, time.Hour, 1, func(m sqlmock.Sqlmock) { m.ExpectPing() })
	assert.Equal(t, []connstate.State{connstate.Connected, connstate.Disconnected}, rec.States(testLabel))
}

// testDBMonitorExportsMetrics checks against the live database at dsn that a provider
// built by NewDBProviderWithMetrics exports the database connection state and pool
// gauges to Prometheus, labeled without credentials.
func testDBMonitorExportsMetrics(t *testing.T, dsn string) {
	t.Helper()
	cfg, err := pgconn.ParseConfig(dsn)
	require.NoError(t, err)
	label := dataSourceLabel(dsn)
	assert.NotContains(t, label, cfg.User)
	assert.NotContains(t, label, cfg.Password)

	pp := &prometheus.Provider{}
	_, err = NewDBProviderWithMetrics(connstate.NewMetrics(pp), pp).Get(t.Context(), Opts{DataSource: dsn, MaxOpenConns: 2, MaxIdleConns: 2})
	require.NoError(t, err)

	// A series exists only after its first Set, and a gather reads each collector on its
	// own, so seeing one series does not imply the others: every series is part of the
	// condition.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		mfs, err := prom.DefaultGatherer.Gather()
		require.NoError(c, err)
		families := map[string]*dto.MetricFamily{}
		for _, mf := range mfs {
			families[mf.GetName()] = mf
		}
		assert.InDelta(c, float64(connstate.Connected), gaugeValue(families["fsc_connection_state"], "endpoint", label), 0, "fsc_connection_state")
		assert.GreaterOrEqual(c, gaugeValue(families["fsc_database_open_connections"], "data_source", label), 1.0, "fsc_database_open_connections")
		for _, name := range []string{"fsc_database_in_use", "fsc_database_idle", "fsc_database_wait_count", "fsc_database_wait_duration_seconds"} {
			assert.GreaterOrEqual(c, gaugeValue(families[name], "data_source", label), 0.0, name)
		}
	}, 5*time.Second, 50*time.Millisecond)
}

// gaugeValue returns the value of the series of mf whose label name equals value, or -1.
func gaugeValue(mf *dto.MetricFamily, name, value string) float64 {
	for _, m := range mf.GetMetric() {
		for _, l := range m.GetLabel() {
			if l.GetName() == name && l.GetValue() == value {
				return m.GetGauge().GetValue()
			}
		}
	}
	return -1
}

func TestDBMonitor_BusyPoolStaysConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db, m, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		db.SetMaxOpenConns(1)
		m.ExpectPing()

		tr, rec, pool, p := newTestMetrics()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { monitorDB(ctx, db, testLabel, 10*time.Millisecond, tr, p); close(done) }()
		synctest.Wait()
		require.Len(t, rec.States(testLabel), 1)

		// Hold the only connection; without the skip, the next ping would time out.
		conn, err := db.Conn(t.Context())
		require.NoError(t, err)
		n := pool["in_use"].SetCallCount()
		// The fake clock crosses the ticks at 10, 20, 30 and 40ms, and each one still
		// exports the pool gauges.
		time.Sleep(45 * time.Millisecond)
		require.Equal(t, n+4, pool["in_use"].SetCallCount())
		require.NoError(t, conn.Close())
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("monitorDB did not return after cancel")
		}
		assert.Equal(t, []connstate.State{connstate.Connected, connstate.Disconnected}, rec.States(testLabel))
	})
}
