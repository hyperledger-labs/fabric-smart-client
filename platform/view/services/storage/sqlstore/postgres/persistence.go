/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"context"
	"database/sql"
	"io/fs"
	"time"

	"github.com/XSAM/otelsql"
	_ "github.com/jackc/pgx/v5/stdlib"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"

	"github.com/hyperledger-labs/fabric-smart-client/internal/retry"
	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

var logger = logging.MustGetLogger()

const driverName = "pgx"

// DefaultStartupConnectTimeout is how long Open waits for the database to become
// reachable when Opts.StartupConnectTimeout is not set.
const DefaultStartupConnectTimeout = 60 * time.Second

// NewDBProvider returns a DBProvider that opens each pool with Open and reports no metrics.
func NewDBProvider() sqlstore.DBProvider[Opts] { return isqlstore.NewPools(key, Open) }

// NewDBProviderWithMetrics returns a DBProvider that opens each pool with Open and then
// monitors it for the lifetime of the process: it reports the pool's reachability as the
// database component of the connection-state metrics and exports its pool statistics.
func NewDBProviderWithMetrics(m *connstate.Metrics, p metrics.Provider) sqlstore.DBProvider[Opts] {
	return isqlstore.NewPools(key, func(ctx context.Context, o Opts) (*sqlstore.RWDB, error) {
		dbs, err := Open(ctx, o)
		if err != nil {
			return nil, err
		}
		label := dataSourceLabel(o.DataSource)
		// Pools are never closed, so the monitor runs until the process exits.
		go monitorDB(context.WithoutCancel(ctx), dbs.WriteDB, label, defaultPingInterval, m.Tracker(connstate.Labels{Component: connstate.ComponentDatabase, Endpoint: label}), p)
		return dbs, nil
	})
}

func key(o Opts) string { return o.DataSource }

// Open opens a connection pool for opts.DataSource and waits until the database answers a
// ping, so a node that starts together with its database does not fail. It retries with
// jittered exponential backoff for opts.StartupConnectTimeout (DefaultStartupConnectTimeout
// if zero or negative), logs each failed attempt, and then returns an error. Logs and the error
// identify the database by its data-source label, never by the DSN. A data source that does
// not parse, or names a file that cannot be read, fails at once. ReadDB and WriteDB share the
// same pool.
func Open(ctx context.Context, opts Opts) (*sqlstore.RWDB, error) {
	if _, err := parseDataSource(opts.DataSource); err != nil {
		return nil, parseFailure("can't parse the postgres data source", err)
	}
	db, err := sqlOpen(opts.DataSource)
	if err != nil {
		return nil, errors.Wrapf(err, "can't open %s database", driverName)
	}

	db.SetMaxOpenConns(opts.MaxOpenConns)
	db.SetMaxIdleConns(opts.MaxIdleConns)
	db.SetConnMaxIdleTime(opts.MaxIdleTime)

	timeout := opts.StartupConnectTimeout
	if timeout <= 0 {
		timeout = DefaultStartupConnectTimeout
	}
	label := dataSourceLabel(opts.DataSource)
	logger.Infof("connecting to database [%s] as role [%s]", label, dataSourceUser(opts.DataSource))
	if err := waitForDB(ctx, db, label, timeout); err != nil {
		_ = db.Close()
		return nil, err
	}
	logger.Debugf("connected to [%s] at [%s], max open connections: %d, max idle connections: %d, max idle time: %v", driverName, label, opts.MaxOpenConns, opts.MaxIdleConns, opts.MaxIdleTime)

	return &sqlstore.RWDB{
		ReadDB:  db,
		WriteDB: db,
	}, nil
}

// parseFailure returns msg as the error of a failed pgx parse, wrapping only the file error
// when the data source names a file pgx cannot read. The pgx error itself quotes the data
// source: its host and user, and its password unless pgx manages to remove it.
func parseFailure(msg string, err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return errors.Wrap(pathErr, msg)
	}
	return errors.New(msg)
}

// pingAttemptTimeout bounds a single ping, so a dial to a host that drops packets fails
// and is retried instead of consuming the whole startup timeout.
const pingAttemptTimeout = 5 * time.Second

// waitForDB pings db until it answers, timeout elapses or ctx ends.
func waitForDB(ctx context.Context, db *sql.DB, label string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	attempt := 0
	err := retry.NewBackoffRunner(retry.Infinitely, 100*time.Millisecond, 5*time.Second).Run(ctx, func() error {
		attempt++
		pingCtx, cancel := context.WithTimeout(ctx, pingAttemptTimeout)
		err := db.PingContext(pingCtx)
		cancel()
		if err != nil {
			logger.Warnf("database [%s] not reachable (attempt %d): %v", label, attempt, err)
		}
		return err
	})
	return errors.Wrapf(err, "database [%s] not reachable within %v", label, timeout)
}

// sqlOpen opens a pool on dataSourceName whose statements are traced through
// the global OpenTelemetry tracer provider.
func sqlOpen(dataSourceName string) (*sql.DB, error) {
	return otelsql.Open(driverName, dataSourceName,
		otelsql.WithAttributes(semconv.DBSystemPostgreSQL),
	)
}

// Opts are the connection options Open uses for one pool.
type Opts struct {
	// DataSource is the Postgres connection string, or the name of a TLS connection that
	// [RegisterTLSConnection] returned. Opts with the same DataSource share one pool.
	DataSource string
	// MaxOpenConns is the maximum number of open connections; zero or negative means no limit.
	MaxOpenConns int
	// MaxIdleConns is the maximum number of idle connections; zero or negative keeps none.
	MaxIdleConns int
	// MaxIdleTime is how long a connection may stay idle before it is closed; zero or
	// negative closes none for being idle.
	MaxIdleTime time.Duration
	// TablePrefix is the prefix of the table names; empty means "fsc". See
	// [sqlstore.NewTableName].
	TablePrefix string
	// TableNameParams are the naming parameters of the table names. See
	// [sqlstore.NewTableName].
	TableNameParams []string
	// StartupConnectTimeout bounds how long Open waits for the database; zero or negative
	// means DefaultStartupConnectTimeout.
	StartupConnectTimeout time.Duration
}
