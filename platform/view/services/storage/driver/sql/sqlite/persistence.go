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

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	sqlcommon "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/common"
)

const (
	maxIdleConnsWrite               = 1
	maxIdleTimeWrite  time.Duration = 0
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

// DbProvider returns the connection pools for a set of Opts. Implementations share
// the pools among all callers that pass the same DataSource.
type DbProvider interface {
	// Get returns the pools of opts.DataSource, opening them under ctx if they are not open yet.
	Get(ctx context.Context, opts Opts) (*common.RWDB, error)
}

func NewDbProvider() DbProvider { return sqlcommon.NewPools(key, open) }

func key(o Opts) string { return o.DataSource }

type Opts struct {
	DataSource      string
	SkipPragmas     bool
	MaxOpenConns    int
	MaxIdleConns    int
	MaxIdleTime     time.Duration
	TablePrefix     string
	TableNameParams []string
	Tracing         *sqlcommon.TracingConfig
}

func open(ctx context.Context, opts Opts) (*common.RWDB, error) {
	logger.Debugf("Opening read db [%v]", opts.DataSource)
	readDB, err := openDB(ctx, opts.DataSource, opts.MaxOpenConns, opts.MaxIdleConns, opts.MaxIdleTime, opts.SkipPragmas, opts.Tracing)
	if err != nil {
		return nil, errors.Wrapf(err, "can't open read %s database", driverName)
	}
	logger.Debugf("Opening write db [%v]", opts.DataSource)
	writeDB, err := openDB(ctx, opts.DataSource, 1, maxIdleConnsWrite, maxIdleTimeWrite, opts.SkipPragmas, opts.Tracing)
	if err != nil {
		_ = readDB.Close()
		return nil, errors.Wrapf(err, "can't open write %s database", driverName)
	}
	return &common.RWDB{
		ReadDB:  readDB,
		WriteDB: writeDB,
	}, nil
}

func openDB(ctx context.Context, dataSourceName string, maxOpenConns, maxIdleConns int, maxIdleTime time.Duration, skipPragmas bool, tracing *sqlcommon.TracingConfig) (*sql.DB, error) {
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

	db, err := sqlOpen(dataSourceName, tracing)
	if err != nil {
		return nil, errors.Wrapf(err, "can't open %s database", driverName)
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxIdleTime(maxIdleTime)

	if err = db.PingContext(ctx); err != nil {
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

func sqlOpen(dataSourceName string, tracing *sqlcommon.TracingConfig) (*sql.DB, error) {
	if tracing == nil {
		return sql.Open(driverName, dataSourceName)
	}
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
