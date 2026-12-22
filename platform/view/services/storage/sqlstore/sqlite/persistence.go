/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlite

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/XSAM/otelsql"
	semconv "go.opentelemetry.io/otel/semconv/v1.25.0"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
)

const (
	maxIdleConnsWrite               = 1
	maxIdleTimeWrite  time.Duration = 0

	// openBusyTimeout is how long after it starts opening a pool openDB still
	// retries a first connection that SQLite refuses with SQLITE_BUSY, waiting
	// openBusyInterval between attempts.
	openBusyTimeout  = 5 * time.Second
	openBusyInterval = 10 * time.Millisecond
)

// defaultPragmas are added to the data source unless skipPragmas is set. modernc
// runs every _pragma DSN parameter on each new connection, so they hold for the
// whole pool. A pragma the data source already sets, as _pragma=name(...) or as
// one of the driver's shorthand keys, is left alone.
var defaultPragmas = []struct {
	name, value string
	shorthands  []string
}{
	{"busy_timeout", "5000", []string{"_busy_timeout", "_timeout"}},
	{"journal_mode", "WAL", []string{"_journal_mode", "_journal"}},
	{"synchronous", "NORMAL", []string{"_synchronous", "_sync"}},
	{"temp_store", "memory", nil},
	{"foreign_keys", "ON", []string{"_foreign_keys", "_fk"}},
}

const driverName = "sqlite"

var logger = logging.MustGetLogger()

// NewDBProvider returns a DBProvider that opens a read pool and a write pool of one
// connection for each DataSource.
func NewDBProvider() sqlstore.DBProvider[Opts] { return isqlstore.NewPools(key, open) }

func key(o Opts) string { return o.DataSource }

// Opts are the connection options a DBProvider opens one SQLite database with.
// MaxOpenConns, MaxIdleConns and MaxIdleTime apply to the read pool; the write pool has one
// connection.
type Opts struct {
	// DataSource is the SQLite database file, as a path or a file: URI; its folder is
	// created if missing. Opts with the same DataSource share one pool.
	DataSource string
	// SkipPragmas leaves out the default pragmas, so that only the pragmas in DataSource apply.
	SkipPragmas bool
	// MaxOpenConns is the maximum number of open read connections; zero or negative means no
	// limit.
	MaxOpenConns int
	// MaxIdleConns is the maximum number of idle read connections; zero or negative keeps none.
	MaxIdleConns int
	// MaxIdleTime is how long a read connection may stay idle before it is closed; zero or
	// negative closes none for being idle.
	MaxIdleTime time.Duration
	// TablePrefix is the prefix of the table names; empty means "fsc". See
	// [sqlstore.NewTableName].
	TablePrefix string
	// TableNameParams are the naming parameters of the table names. See
	// [sqlstore.NewTableName].
	TableNameParams []string
}

func open(ctx context.Context, opts Opts) (*sqlstore.RWDB, error) {
	logger.Debugf("Opening read db [%v]", opts.DataSource)
	readDB, err := openDB(ctx, opts.DataSource, opts.MaxOpenConns, opts.MaxIdleConns, opts.MaxIdleTime, opts.SkipPragmas)
	if err != nil {
		return nil, errors.Wrapf(err, "can't open read %s database", driverName)
	}
	logger.Debugf("Opening write db [%v]", opts.DataSource)
	writeDB, err := openDB(ctx, opts.DataSource, 1, maxIdleConnsWrite, maxIdleTimeWrite, opts.SkipPragmas)
	if err != nil {
		_ = readDB.Close()
		return nil, errors.Wrapf(err, "can't open write %s database", driverName)
	}
	return &sqlstore.RWDB{
		ReadDB:  readDB,
		WriteDB: writeDB,
	}, nil
}

func openDB(ctx context.Context, dataSourceName string, maxOpenConns, maxIdleConns int, maxIdleTime time.Duration, skipPragmas bool) (*sql.DB, error) {
	// Create directories if they do not exist, as SQLite cannot create the database file
	// otherwise (SQLITE_CANTOPEN, see isCantOpen)
	path := getDir(dataSourceName)
	if err := os.MkdirAll(path, 0o750); err != nil {
		logger.Warnf("failed creating dir [%s]: %s", path, err)
	}

	// sqlite can handle concurrent reads in WAL mode if the writes are throttled in 1 connection
	if skipPragmas {
		if !strings.Contains(dataSourceName, "WAL") {
			logger.Warn("skipping default pragmas. Set at least ?_pragma=journal_mode(WAL) or similar in the dataSource to prevent SQLITE_BUSY errors")
		}
	} else {
		dataSourceName = withDefaultPragmas(dataSourceName)
	}

	db, err := sqlOpen(dataSourceName)
	if err != nil {
		return nil, errors.Wrapf(err, "can't open %s database", driverName)
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxIdleTime(maxIdleTime)

	// When several pools open a new file at once, one connection switches it to
	// WAL and SQLite can refuse the others with SQLITE_BUSY without waiting for
	// busy_timeout. A failed ping keeps no connection, so the next attempt runs
	// the pragmas again, and journal_mode(WAL) is a no-op once the file is in WAL.
	start := time.Now()
	err = db.PingContext(ctx)
	for isBusy(err) && time.Since(start) < openBusyTimeout {
		time.Sleep(openBusyInterval)
		err = db.PingContext(ctx)
	}
	if err != nil {
		_ = db.Close()
		if isCantOpen(err) {
			return nil, errors.Wrapf(err, "can't open %s database file, check that its folder exists and is writable", driverName)
		}
		return nil, errors.Wrapf(err, "can't connect to %s database, check the pragmas in the data source", driverName)
	}
	logger.Debugf("connected to [%s], max open connections: %d", driverName, maxOpenConns)

	return db, nil
}

// withDefaultPragmas appends each of defaultPragmas that dataSourceName does not
// already set as a _pragma query parameter. A query that does not parse gets no
// defaults; the driver reports it when the first connection opens.
func withDefaultPragmas(dataSourceName string) string {
	_, query, _ := strings.Cut(dataSourceName, "?")
	q, err := url.ParseQuery(query)
	if err != nil {
		return dataSourceName
	}
	set := make(map[string]bool)
	for _, p := range q["_pragma"] {
		name, _, _ := strings.Cut(p, "(")
		name, _, _ = strings.Cut(name, "=")
		if _, n, ok := strings.Cut(name, "."); ok { // schema-qualified, e.g. main.synchronous
			name = n
		}
		set[strings.ToLower(strings.TrimSpace(name))] = true
	}
	var b strings.Builder
	b.WriteString(dataSourceName)
	sep := "?"
	if strings.Contains(dataSourceName, "?") {
		sep = "&"
	}
	for _, p := range defaultPragmas {
		if set[p.name] || slices.ContainsFunc(p.shorthands, q.Has) {
			continue
		}
		b.WriteString(sep + "_pragma=" + p.name + "(" + p.value + ")")
		sep = "&"
	}
	return b.String()
}

// sqlOpen opens a pool on dataSourceName whose statements are traced through
// the global OpenTelemetry tracer provider.
func sqlOpen(dataSourceName string) (*sql.DB, error) {
	return otelsql.Open(driverName, dataSourceName, otelsql.WithAttributes(semconv.DBSystemSqlite))
}

func getDir(dataSourceName string) string {
	if strings.HasPrefix(dataSourceName, "file:") {
		u, err := url.Parse(dataSourceName)
		if err != nil {
			return ""
		}
		return filepath.Dir(u.Path)
	}
	return filepath.Dir(dataSourceName)
}

// isCantOpen reports whether err is a SQLite error with primary code SQLITE_CANTOPEN,
// extended codes included: SQLite cannot open the database file, for example because its
// folder does not exist or is not writable, or because the path names a folder.
func isCantOpen(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CANTOPEN
}

// isBusy reports whether err is a SQLite error with primary code SQLITE_BUSY,
// extended codes included: another connection holds the lock it needs.
func isBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}
