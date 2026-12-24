/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package migrate records a schema version per SQL store and brings each store
// up to date by running its ordered SQL steps.
//
// # Versions table
//
// Every table prefix has one versions table, <prefix>_schema_versions, with one
// row per store:
//
//	CREATE TABLE IF NOT EXISTS <prefix>_schema_versions (
//	    store       TEXT PRIMARY KEY, -- the store's primary table name
//	    version     INT NOT NULL,     -- highest step applied
//	    readable_by INT NOT NULL      -- highest contract step applied, 0 if none
//	);
//
// The prefix is the configured tablePrefix, lowercased, or "fsc" when empty. A
// missing row means no step has run. A binary opens a store whose readable_by is
// at most the latest step it knows, also when version is above it: such a binary
// lacks only steps that keep the store readable for it.
//
// # Openers table
//
// <prefix>_schema_openers records which binaries use each store. Migrate
// creates it together with the versions table, and on a store with nothing
// pending if it is missing:
//
//	CREATE TABLE IF NOT EXISTS <prefix>_schema_openers (
//	    store        TEXT NOT NULL,      -- as in the versions table
//	    node         TEXT NOT NULL,      -- the node's FSC id, see WithNode
//	    highest_step INT NOT NULL,       -- the latest step the opening binary knows
//	    opened_at    TIMESTAMP NOT NULL, -- the database's clock (UTC) at the last open
//	    PRIMARY KEY (store, node, highest_step)
//	);
//
// Every successful Migrate, including one WithCheckOnly, upserts the row of its
// store, node and latest step and reads readable_by again in the same
// transaction, so a binary that opens the store while a contract step runs
// refuses it once the step has committed and leaves no row. Replicas of one node share an FSC id, so the key includes
// highest_step: replicas on different binaries keep separate rows, and a row
// stays until WithForgetOpeners deletes it.
//
// # Locking
//
// Migrate reads the store's row without taking the migration lock, so a store
// with nothing pending never waits for a running migration. When steps are
// pending:
//
//   - On Postgres, Migrate takes a dedicated connection and holds a session-level
//     advisory lock keyed by the versions table name while it creates the
//     versions and openers tables and runs the steps. Every 10 seconds a waiting
//     migrator logs the session holding the lock: its pid, application_name,
//     state and how long its current statement has run. The wait ends with ctx,
//     or with an error naming the holder after WithLockTimeout. Each step runs in
//     its own transaction on that connection.
//   - On SQLite, each step runs in its own BEGIN IMMEDIATE transaction on a
//     dedicated connection from the pool it is given; pass the
//     single-connection write pool. On a fresh store (see Contract steps) whose
//     pending steps include a contract step, one such transaction holds all of
//     them and the creation of the versions and openers tables, so a migrator
//     on another pool finds the store either fresh or migrated, never in
//     between, and a failed step leaves it fresh. If a binary that lacks the
//     contract step opened the store meanwhile, the transaction stops before
//     that step and commits the steps before it; WithContract instead fails
//     with ErrOlderOpener and rolls all of them back. Within a process that
//     pool serializes migrators. On a file, another pool reads the last commit
//     and its own BEGIN IMMEDIATE waits for the transaction up to the
//     connection's busy_timeout, once for the whole migration; on a
//     shared-cache database its reads wait too, until ctx ends.
//
// InProgress reports whether a Migrate call of this process waits for the lock or
// runs steps; a node reports it on /readyz.
//
// Each step's transaction re-reads the row and skips the step if another
// migrator applied it meanwhile, then runs the step's statements and updates the
// row. A failed step rolls back, leaves the row at the previous version, and
// stops the migration; on a fresh SQLite store migrated in one transaction, all
// its steps roll back.
//
// # Contract steps
//
// An expand step, the default, leaves the store readable by binaries that lack
// it: it adds tables, columns or indexes. A contract step (Step.Contract) drops
// or rewrites what such binaries read. Its transaction raises readable_by to its
// version, so binaries that lack it refuse the store with ErrSchemaTooNew
// instead of misreading it.
//
// Migrate runs a contract step only WithContract, or on a fresh store: one
// that had neither a row nor its primary table (StoreName) when Migrate read
// it, on which no other migrator has applied a step since, and that no binary
// lacking the step has opened since. Another migrator records its opener row
// only after its steps commit, so a step it applied makes the store not fresh.
// A store without a row whose table exists was created by a binary without
// versioning, which may still read it, so it is not fresh. Otherwise
// Migrate stops before the step, logs that the step is pending, and returns
// with the store at its current version; later steps wait too. The binary that
// ships a contract step therefore works on the store both before and after it.
//
// Before a contract step runs, its transaction reads the openers table and
// fails with ErrOlderOpener if a row of the store names a highest_step below the
// step's version. On Postgres it first locks the openers table against writes,
// so an open that records itself meanwhile waits until the step commits; on
// SQLite the step's BEGIN IMMEDIATE does the same.
//
// A binary that no longer works on the store before a contract step marks the
// step Step.Required. Migrate then refuses the store while the step is pending,
// once the steps before it ran: it fails with ErrContractPending, which matches
// ErrPending, names the step and node migrate --contract, and records no opener
// row. A fresh store runs the step at once, so it is never refused. On
// Postgres, a binary that finds the step pending first waits for the migration
// lock, in case another migrator runs it on a fresh store; on SQLite no other
// migrator sees a fresh store before all its steps commit.
//
// # Rules for steps
//
//   - Steps are numbered 1, 2, 3, ... in the order they run.
//   - A step that has been released is never edited, reordered or removed:
//     databases that already applied it will not run it again. Step.Hash and
//     the migratetest package check this for the SQL part of a step; a Go
//     function of a released step must not change either.
//   - A step that is not a contract step keeps the store readable by binaries
//     that lack it, so a node that has not been upgraded yet keeps working
//     against a migrated database.
//   - A contract step first rewrites rows still in the old form, which binaries
//     that lack it may have written until it ran, and then drops what they need.
//
// # SQL script
//
// WithSQLOutput makes Migrate print the steps it would run as a Postgres script
// instead of running them, for a schema-change tool such as Liquibase or Flyway.
// For each versions table it prints the CREATE TABLE IF NOT EXISTS of the
// versions and openers tables, and for each step a comment naming the store,
// the version and the name, then BEGIN, the step's SQL, the upsert of the
// store's row in the versions table, and COMMIT. Like Migrate, each step first
// takes the migration lock and fails unless the store is still at the version
// before the step, and a contract step locks the openers table and fails while
// a binary that lacks it opens the store; so a script applied after the store
// moved on stops instead of undoing a step. A step's Go function cannot be
// printed. On a new store, one with neither a row nor its primary table, a
// step's Go does nothing, so the script covers it completely; on any other
// store the script stops before the first pending step that has Go, and
// Migrate fails with ErrGoStep.
//
// # Trust boundary
//
// The versions table decides which SQL runs against the database: whoever can
// write it can make a node skip steps or refuse to start. Grant write access to
// it only to the roles that run migrations.
package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/db"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

var logger = logging.MustGetLogger()

var (
	// ErrSchemaTooNew is returned when the database was migrated by a binary
	// that knows more steps than this one, so this binary cannot read it.
	ErrSchemaTooNew = errors.New("schema is newer than this binary supports")
	// ErrPending is returned by WithCheckOnly when the store has steps to run.
	// Its text names `node migrate`, the FSC command that runs them.
	ErrPending = errors.New("schema migration pending; run node migrate")
	// ErrOlderOpener is returned when a contract step cannot run because the
	// openers table records a binary that lacks the step.
	ErrOlderOpener = errors.New("store is opened by a binary that lacks the contract step")
	// ErrContractPending is returned when a Required contract step has not
	// run. It matches ErrPending, and its text names node migrate --contract.
	ErrContractPending error = contractPending{}
	// ErrGoStep is returned with WithSQLOutput when a store that is not new has a
	// pending step with a Go function, which a script cannot hold. Its text
	// names `node migrate`, which runs the step.
	ErrGoStep = errors.New("pending schema step runs Go code; run node migrate for it")
)

// contractPending is the type of ErrContractPending.
type contractPending struct{}

func (contractPending) Error() string {
	return "required contract step has not run; run node migrate --contract"
}

// Is makes ErrContractPending match ErrPending.
func (contractPending) Is(target error) bool { return target == ErrPending }

// errHeldBack stops a migration before a contract step it may not run.
var errHeldBack = errors.New("contract step held back")

// errAppliedMeanwhile reports that another migrator applied a step first.
var errAppliedMeanwhile = errors.New("step applied meanwhile")

// Dialect selects the SQL dialect and the locking strategy.
type Dialect string

const (
	// SQLite is the SQLite dialect.
	SQLite Dialect = "sqlite"
	// Postgres is the Postgres dialect.
	Postgres Dialect = "postgres"
)

// Step is one schema change. SQL and then Go run in a single transaction
// together with the update of the store's version, so a step cannot hold
// statements that refuse to run inside a transaction, such as Postgres CREATE
// INDEX CONCURRENTLY.
type Step struct {
	// Version is the step's position, starting at 1.
	Version int
	// Name describes the step in logs and errors.
	Name string
	// SQL holds the statements to run, in order.
	SQL []string
	// Go, if set, runs after SQL, for changes SQL cannot express such as
	// backfilling a value computed in Go. q runs statements in the step's
	// transaction; Go must not run BEGIN, COMMIT or ROLLBACK. An error rolls
	// the step back, and on a fresh SQLite store with a pending contract step
	// every step before it; see the package documentation.
	Go func(ctx context.Context, q Execer) error
	// Contract marks a step that drops or rewrites what binaries without it
	// read; see the package documentation.
	Contract bool
	// Required marks a contract step without which this binary does not open
	// the store; see the package documentation. Hash does not cover it, so a
	// release may require a contract step an earlier release shipped.
	Required bool
}

// Hash returns the hex SHA-256 of the step's version, name, SQL statements and,
// for a contract step, the Contract flag. Each field is length-prefixed, so steps
// that differ in any field, or whose statements are split differently, hash
// differently. Go is not covered.
func (s Step) Hash() string {
	h := sha256.New()
	write := func(v string) {
		_ = binary.Write(h, binary.BigEndian, uint64(len(v)))
		_, _ = h.Write([]byte(v))
	}
	write(strconv.Itoa(s.Version))
	write(s.Name)
	_ = binary.Write(h, binary.BigEndian, uint64(len(s.SQL)))
	for _, stmt := range s.SQL {
		write(stmt)
	}
	if s.Contract {
		write("contract") // after the counted statements, so it cannot pass for one
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Execer runs statements. *sql.DB, *sql.Conn and *sql.Tx implement it.
type Execer interface {
	// ExecContext runs query with args without returning rows.
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	// QueryContext runs query with args and returns its rows.
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	// QueryRowContext runs query with args and returns at most one row.
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Versioned is implemented by stores whose schema is managed by Migrate.
type Versioned interface {
	// StoreName identifies the store's row in the versions table. It is the
	// store's primary table name, which is unique per database.
	StoreName() string
	// Steps returns all steps of the store, ordered by Version.
	Steps() []Step
}

type options struct {
	checkOnly     bool
	contract      bool
	node          string
	forgetOpeners []string
	lockTimeout   time.Duration
	script        *script
}

// Option configures Migrate.
type Option func(*options) error

// processOptions apply before the options of every Migrate call; see
// SetProcessOptions. processOptionsCallMu serializes SetProcessOptions callers
// until restore runs; processOptionsMu guards reads and writes of processOptions.
var (
	processOptionsCallMu sync.Mutex
	processOptionsMu     sync.Mutex
	processOptions       []Option
)

// SetProcessOptions makes every Migrate call of this process apply opts before
// its own options, until restore is called. A call blocks until the restore of
// the previous call has run, so concurrent callers run one after the other and
// never see each other's options. The caller must call restore, for example
// with defer: until it does, every later call blocks, and a nested call on the
// same goroutine deadlocks. Calling restore more than once is a no-op.
//
// It exists for node.Node.Migrate, which passes its options to the stores that
// the SDKs open in their Init while it runs; a long-running node must not call
// it, since it affects every store the process opens meanwhile.
func SetProcessOptions(opts ...Option) (restore func()) {
	processOptionsCallMu.Lock()
	processOptionsMu.Lock()
	old := processOptions
	processOptions = opts
	processOptionsMu.Unlock()
	return sync.OnceFunc(func() {
		processOptionsMu.Lock()
		processOptions = old
		processOptionsMu.Unlock()
		processOptionsCallMu.Unlock()
	})
}

func newOptions(opts []Option) (options, error) {
	processOptionsMu.Lock()
	opts = append(slices.Clone(processOptions), opts...)
	processOptionsMu.Unlock()
	o := options{}
	for _, opt := range opts {
		if err := opt(&o); err != nil {
			return options{}, errors.WithMessage(err, "failed applying migrate option")
		}
	}
	return o, nil
}

// WithCheckOnly makes Migrate run no step and create no table. It returns
// ErrPending if a step that Migrate would run is pending, or
// ErrContractPending, which matches ErrPending, if a Required contract step has
// not run; otherwise it records the opener, as Migrate does. Any other contract
// step that Migrate would not run, and the steps after it, do not count (see
// WithContract). CreateSchema with WithCheckOnly does not call CreateSchema on a
// store that is not Versioned. This is the behavior a store needs under
// skipCreateTable: true.
func WithCheckOnly() Option {
	return func(o *options) error {
		o.checkOnly = true
		return nil
	}
}

// CheckOnly reports whether opts make Migrate run no step: they hold WithCheckOnly or
// WithSQLOutput. It ignores an option that fails and the options SetProcessOptions set.
func CheckOnly(opts ...Option) bool {
	var o options
	for _, opt := range opts {
		_ = opt(&o)
	}
	return o.checkOnly
}

// WithSQLOutput makes Migrate print the steps it would run to w as a Postgres
// script, as the package documentation describes, and implies WithCheckOnly. It
// returns what WithCheckOnly returns, except that it records no opener row and
// fails with ErrGoStep where the script stops before a Go step, and with
// ErrContractPending when the script leaves out a Required contract step. A store that
// Migrate reaches again with the same option is printed once. It fails on a
// SQLite store.
func WithSQLOutput(w io.Writer) Option {
	sc := &script{w: w, tables: map[string]bool{}, stores: map[string]bool{}}
	return func(o *options) error {
		o.checkOnly = true
		o.script = sc
		return nil
	}
}

// WithContract makes Migrate run pending contract steps; see the package
// documentation. With WithCheckOnly, pending contract steps count as pending,
// and a binary that lacks the first one fails the check with ErrOlderOpener.
func WithContract() Option {
	return func(o *options) error {
		o.contract = true
		return nil
	}
}

// WithForgetOpeners makes Migrate delete the rows of nodes from the store's
// openers table before it runs any step, so that a contract step no longer
// waits for them. It has no effect WithCheckOnly. Replicas of one node share
// its FSC id: forget a node only once none of its replicas runs a binary that
// lacks the contract step.
func WithForgetOpeners(nodes ...string) Option {
	return func(o *options) error {
		o.forgetOpeners = append(o.forgetOpeners, nodes...)
		return nil
	}
}

// WithNode sets the node recorded in the openers table, the node's FSC id.
// Without it the node is recorded as the empty string.
func WithNode(id string) Option {
	return func(o *options) error {
		o.node = id
		return nil
	}
}

// WithLockTimeout bounds how long a Postgres migrator waits for the migration
// lock; it then fails with an error that names the holder. Zero, the default,
// waits until ctx ends. A negative d makes Migrate fail.
func WithLockTimeout(d time.Duration) Option {
	return func(o *options) error {
		if d < 0 {
			return errors.Errorf("lock timeout must not be negative, got %s", d)
		}
		o.lockTimeout = d
		return nil
	}
}

var (
	// lockPollInterval is how often a waiting Postgres migrator retries the lock.
	lockPollInterval = 500 * time.Millisecond
	// lockLogInterval is how often a waiting Postgres migrator logs that it waits.
	lockLogInterval = 10 * time.Second
)

var tableNames = db.NewTableNameCreator("fsc")

// inProgress counts the Migrate calls of this process that have steps pending and
// are waiting for the migration lock or running steps.
var inProgress atomic.Int64

// InProgress reports whether a Migrate call of this process is waiting for the
// migration lock or running steps. A node reports it as not ready while it is.
func InProgress() bool { return inProgress.Load() > 0 }

// CreateSchema prepares obj's schema: it runs Migrate with opts if obj
// implements Versioned, and obj.CreateSchema otherwise. sqlDB is the pool Migrate
// uses; see the package documentation for which pool each dialect needs.
func CreateSchema(ctx context.Context, sqlDB *sql.DB, d Dialect, prefix string, obj interface{ CreateSchema(context.Context) error }, opts ...Option) error {
	if v, ok := obj.(Versioned); ok {
		return Migrate(ctx, sqlDB, d, prefix, v, opts...)
	}
	o, err := newOptions(opts)
	if err != nil {
		return err
	}
	if o.checkOnly {
		return nil
	}
	return obj.CreateSchema(ctx)
}

// Migrate brings v's schema up to date: it runs every step of v whose version
// is above the one recorded in <prefix>_schema_versions, up to the first
// contract step it may not run, records each applied step, and records the
// opener in <prefix>_schema_openers. It returns ErrSchemaTooNew if the
// database records a readable_by above v's latest step, ErrPending with
// WithCheckOnly when steps it would run are pending, naming each pending step,
// ErrContractPending when a Required contract step has not run, ErrOlderOpener
// when a binary that lacks a contract step opens the store, and an error naming
// the store and the step when a step fails. The package documentation describes
// contract steps and the locking.
func Migrate(ctx context.Context, sqlDB *sql.DB, d Dialect, prefix string, v Versioned, opts ...Option) error {
	o, err := newOptions(opts)
	if err != nil {
		return err
	}
	store, steps := v.StoreName(), v.Steps()
	var required *Step
	for i, s := range steps {
		if s.Version != i+1 {
			return errors.Errorf("store [%s]: step [%s] has version %d, expected %d", store, s.Name, s.Version, i+1)
		}
		if s.Required && !s.Contract {
			return errors.Errorf("store [%s]: step %d [%s] is required but not a contract step", store, s.Version, s.Name)
		}
		if s.Required {
			required = &steps[i]
		}
	}
	table, err := tableNames.CreateTableName(prefix, "schema_versions")
	if err != nil {
		return errors.Wrapf(err, "store [%s]: invalid table prefix", store)
	}
	openers, err := tableNames.CreateTableName(prefix, "schema_openers")
	if err != nil {
		return errors.Wrapf(err, "store [%s]: invalid table prefix", store)
	}
	if o.script != nil && d != Postgres {
		return errors.Errorf("store [%s]: the SQL script supports Postgres only, not %s", store, d)
	}
	if err := register(sqlDB, table, store, v); err != nil {
		return err
	}

	version, readableBy, err := readVersion(ctx, sqlDB, d, table, store, len(steps))
	if err != nil {
		return err
	}
	// A binary behind the store's version, which readable_by allowed, has nothing pending.
	pending := steps[min(version, len(steps)):]
	contract := slices.IndexFunc(pending, func(s Step) bool { return s.Contract })
	fresh := false
	if version == 0 && (contract >= 0 || o.script != nil) {
		// A store without a row whose primary table exists was created by a
		// binary without versioning, which may still read it. A script holds
		// the Go steps of a fresh store only. WithContract runs the contract
		// step anyway, but on SQLite a fresh store still migrates in one
		// transaction.
		exists, err := tableExists(ctx, sqlDB, d, store)
		if err != nil {
			return errors.Wrapf(err, "store [%s]: failed to look up its table", store)
		}
		fresh = !exists
	}
	runnable := pending
	if contract >= 0 && !o.contract && !fresh {
		// Cut here, before the lock, so that every open of a store whose
		// contract step waits does not take the migration lock.
		runnable = pending[:contract]
		logHeldBack(store, pending[contract:])
	}
	if o.checkOnly && contract >= 0 && o.contract {
		if err := checkOpeners(ctx, sqlDB, d, openers, store, pending[contract]); err != nil {
			return err
		}
	}
	if o.script != nil {
		return o.script.print(table, openers, store, version, readableBy, fresh, runnable, len(steps), required)
	}
	if o.checkOnly && len(runnable) > 0 {
		return errors.Wrapf(ErrPending, "store [%s] is at version %d, binary expects %d; pending: %s", store, version, len(steps), describe(runnable))
	}
	if !o.checkOnly && len(o.forgetOpeners) > 0 {
		if err := forgetOpeners(ctx, sqlDB, d, openers, store, o.forgetOpeners); err != nil {
			return err
		}
	}
	if len(runnable) > 0 && !o.checkOnly {
		if err := run(ctx, sqlDB, d, table, openers, store, runnable, len(steps), o, fresh); err != nil {
			return err
		}
	} else if !o.checkOnly {
		// A database migrated before the openers table existed has none yet.
		ok, err := tableExists(ctx, sqlDB, d, openers)
		if err != nil {
			return errors.Wrapf(err, "store [%s]: failed to look up [%s]", store, openers)
		}
		// A required step that is pending may be running right now, on a store that
		// was fresh to another migrator: on Postgres, waiting for its lock lets
		// recordOpener see the step instead of refusing the store. On SQLite a fresh
		// store is never seen half-migrated, so run waits for nothing there; it
		// creates the openers table if it is missing.
		if !ok || required != nil && required.Version > version {
			if err := run(ctx, sqlDB, d, table, openers, store, nil, len(steps), o, false); err != nil {
				return err
			}
		}
	}
	return recordOpener(ctx, sqlDB, d, table, openers, store, o, len(steps), required)
}

// logHeldBack logs that the contract step held[0] waits for node migrate
// --contract, and so do the steps after it.
func logHeldBack(store string, held []Step) {
	logger.Warnf("store [%s]: contract step %d [%s] is pending and %d step(s) wait for it; run node migrate --contract once every binary that opens the store knows it", store, held[0].Version, held[0].Name, len(held)-1)
}

// forgetOpeners deletes the rows of nodes for store from the openers table, if
// the table exists.
func forgetOpeners(ctx context.Context, sqlDB *sql.DB, d Dialect, openers, store string, nodes []string) error {
	ok, err := tableExists(ctx, sqlDB, d, openers)
	if err != nil {
		return errors.Wrapf(err, "store [%s]: failed to look up [%s]", store, openers)
	}
	if !ok {
		return nil
	}
	for _, node := range nodes {
		res, err := sqlDB.ExecContext(ctx, "DELETE FROM "+openers+" WHERE store = $1 AND node = $2", store, node) //nolint:gosec // table name comes from configuration, not user input
		if err != nil {
			return errors.Wrapf(err, "store [%s]: failed to forget opener [%s]", store, node)
		}
		n, _ := res.RowsAffected()
		logger.Infof("store [%s]: forgot %d opener row(s) of node [%s]", store, n, node)
	}
	return nil
}

// openersColumns is the column list of the openers table.
const openersColumns = "store TEXT NOT NULL, node TEXT NOT NULL, highest_step INT NOT NULL, opened_at TIMESTAMP NOT NULL, PRIMARY KEY (store, node, highest_step)"

// versionsColumns is the column list of the versions table.
const versionsColumns = "store TEXT PRIMARY KEY, version INT NOT NULL, readable_by INT NOT NULL"

// upsertVersion is the statement that records a step in the versions table %s.
const upsertVersion = "INSERT INTO %s (store, version, readable_by) VALUES (%s, %s, %s) ON CONFLICT (store) DO UPDATE SET version = excluded.version, readable_by = excluded.readable_by"

// script is the output of WithSQLOutput. tables and stores record what it has
// printed, so a versions table and a store are printed once.
type script struct {
	mu     sync.Mutex
	w      io.Writer
	tables map[string]bool
	stores map[string]bool
}

// print writes the script of pending, the steps Migrate would run on store at
// version and readableBy, unless it printed store before, and returns ErrPending
// if pending is not empty. Unless fresh, it stops before the first step with Go
// and returns ErrGoStep. It returns ErrContractPending if required, the last
// Required step, is above version and not in the script.
func (sc *script) print(table, openers, store string, version, readableBy int, fresh bool, pending []Step, latest int, required *Step) error {
	printed, stop := pending, error(nil)
	if i := slices.IndexFunc(pending, func(s Step) bool { return s.Go != nil }); i >= 0 && !fresh {
		printed = pending[:i]
		stop = errors.Wrapf(ErrGoStep, "store [%s] is at version %d; step %d [%s] runs Go code", store, version, pending[i].Version, pending[i].Name)
	}

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.stores[table+"\x00"+store] {
		sc.stores[table+"\x00"+store] = true
		var b strings.Builder
		if !sc.tables[table] {
			sc.tables[table] = true
			fmt.Fprintf(&b, "-- versions table [%s] and openers table [%s]\n", table, openers)
			fmt.Fprintf(&b, "CREATE TABLE IF NOT EXISTS %s (%s);\n", table, versionsColumns)
			fmt.Fprintf(&b, "CREATE TABLE IF NOT EXISTS %s (%s);\n\n", openers, openersColumns)
		}
		for _, s := range printed {
			if s.Contract {
				readableBy = s.Version
			}
			fmt.Fprintf(&b, "-- store [%s] step %d [%s]\nBEGIN;\n", store, s.Version, s.Name)
			// As applyStep does: wait for the migration lock, and refuse a store that
			// moved on since the script was printed.
			fmt.Fprintf(&b, "SELECT pg_advisory_xact_lock(%d);\n", lockKey(table))
			fmt.Fprintf(&b, "DO $$ BEGIN IF coalesce((SELECT version FROM %s WHERE store = %s), 0) <> %d THEN RAISE EXCEPTION %s; END IF; END $$;\n",
				table, quoteLiteral(store), s.Version-1, quoteLiteral(fmt.Sprintf("store [%s] is not at version %d; print the script again", store, s.Version-1)))
			if s.Contract {
				fmt.Fprintf(&b, "LOCK TABLE %s IN SHARE ROW EXCLUSIVE MODE;\n", openers)
				fmt.Fprintf(&b, "DO $$ BEGIN IF EXISTS (SELECT 1 FROM %s WHERE store = %s AND highest_step < %d) THEN RAISE EXCEPTION %s; END IF; END $$;\n",
					openers, quoteLiteral(store), s.Version, quoteLiteral(fmt.Sprintf("store [%s] is opened by a binary that lacks contract step %d", store, s.Version)))
			}
			for _, stmt := range s.SQL {
				b.WriteString(strings.TrimSuffix(strings.TrimSpace(stmt), ";") + ";\n")
			}
			fmt.Fprintf(&b, upsertVersion+";\nCOMMIT;\n\n", table, quoteLiteral(store), strconv.Itoa(s.Version), strconv.Itoa(readableBy))
		}
		if stop != nil {
			fmt.Fprintf(&b, "-- store [%s]: the script stops before step %d [%s], which runs Go code; run node migrate for it\n\n", store, pending[len(printed)].Version, pending[len(printed)].Name)
		}
		if _, err := io.WriteString(sc.w, b.String()); err != nil {
			return errors.Wrapf(err, "store [%s]: failed to write the SQL script", store)
		}
	}
	if stop != nil {
		return stop
	}
	if required != nil && required.Version > version && !slices.ContainsFunc(printed, func(s Step) bool { return s.Version == required.Version }) {
		return errors.Wrapf(ErrContractPending, "store [%s]: step %d [%s]", store, required.Version, required.Name)
	}
	if len(pending) > 0 {
		return errors.Wrapf(ErrPending, "store [%s] is at version %d, binary expects %d; pending: %s", store, version, latest, describe(pending))
	}
	return nil
}

// quoteLiteral returns s as a SQL string literal.
func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// recordOpener upserts the row of store, o.node and latest with the database's
// current UTC time, then reads the store's row in the versions table again in
// the same transaction and rolls back with ErrSchemaTooNew if a contract step
// this binary lacks committed meanwhile, and with ErrPending if the store's
// readable_by is below required, the last Required step, if any, with
// ErrContractPending; a refused
// binary leaves no row. The read is a statement of its own: on Postgres a
// statement that waited for a contract step's lock on the openers table keeps
// the snapshot it took before waiting, so only a later statement sees the step.
// Migrate makes sure both tables exist unless WithCheckOnly is set; then a
// missing table fails the open. The upsert needs SELECT, INSERT and UPDATE.
func recordOpener(ctx context.Context, sqlDB *sql.DB, d Dialect, table, openers, store string, o options, latest int, required *Step) (err error) {
	now := "CURRENT_TIMESTAMP" // UTC on SQLite
	if d == Postgres {
		now = "(now() AT TIME ZONE 'UTC')"
	}
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return errors.Wrapf(err, "store [%s]: failed to record opener in [%s]", store, openers)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+openers+" (store, node, highest_step, opened_at) VALUES ($1, $2, $3, "+now+") ON CONFLICT (store, node, highest_step) DO UPDATE SET opened_at = excluded.opened_at", store, o.node, latest); err != nil { //nolint:gosec // table name comes from configuration, not user input
		return errors.Wrapf(err, "store [%s]: failed to record opener in [%s]", store, openers)
	}
	_, readableBy, err := readRow(ctx, tx, table, store, latest)
	if err != nil {
		return err
	}
	if required != nil && readableBy < required.Version {
		return errors.Wrapf(ErrContractPending, "store [%s]: step %d [%s]", store, required.Version, required.Name)
	}
	if err := tx.Commit(); err != nil {
		return errors.Wrapf(err, "store [%s]: failed to record opener in [%s]", store, openers)
	}
	return nil
}

// describe lists steps as "step <n> [<name>]", comma-separated, with
// " (contract)" after a contract step.
func describe(steps []Step) string {
	names := make([]string, len(steps))
	for i, s := range steps {
		names[i] = fmt.Sprintf("step %d [%s]", s.Version, s.Name)
		if s.Contract {
			names[i] += " (contract)"
		}
	}
	return strings.Join(names, ", ")
}

// run takes the migration lock on Postgres, creates the versions and openers
// tables, and runs pending in order. Postgres CREATE TABLE IF NOT EXISTS is not
// safe against concurrent callers, so both tables are created under the lock.
// fresh reports that Migrate found neither a row nor the store's table. A
// contract step runs only with o.contract, or on a fresh store that no binary
// lacking the step has opened since and on which no other migrator applied a
// step meanwhile; otherwise run stops before it. On SQLite, a fresh store
// migrates in one transaction; see the package documentation.
func run(ctx context.Context, sqlDB *sql.DB, d Dialect, table, openers, store string, pending []Step, latest int, o options, fresh bool) (err error) {
	inProgress.Add(1)
	defer inProgress.Add(-1)

	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return errors.Wrapf(err, "store [%s]: failed to get connection", store)
	}
	defer func() { _ = conn.Close() }()
	if d == Postgres {
		unlock, err := lock(ctx, conn, table, store, o.lockTimeout)
		if err != nil {
			return err
		}
		defer unlock()
	}
	// Decided before the loop, which clears fresh once another migrator wrote.
	step := apply
	if d == SQLite && fresh {
		if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return errors.Wrapf(err, "store [%s]: failed to begin the migration", store)
		}
		defer func() { err = finish(ctx, conn, err) }()
		step = applyStep
	}
	for _, t := range [][2]string{
		{table, versionsColumns},
		{openers, openersColumns},
	} {
		if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+t[0]+" ("+t[1]+")"); err != nil {
			return errors.Wrapf(err, "store [%s]: failed to create [%s]", store, t[0])
		}
	}
	for i, s := range pending {
		err := step(ctx, conn, d, table, openers, store, s, latest, o.contract, fresh)
		if errors.Is(err, errAppliedMeanwhile) {
			// Another migrator wrote the store and may not know the contract
			// step, and its opener row may not exist yet.
			fresh = false
			continue
		}
		if errors.Is(err, errHeldBack) {
			logHeldBack(store, pending[i:])
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// registeredKey identifies one version row: the drivers share one pool per
// data source, so the pool stands for the database.
type registeredKey struct {
	db           *sql.DB
	table, store string
}

// registered maps each version row to the type that uses it, so two different
// stores cannot share one version row in a process.
var (
	registeredMu sync.Mutex
	registered   = map[registeredKey]reflect.Type{}
)

func register(sqlDB *sql.DB, table, store string, v Versioned) error {
	registeredMu.Lock()
	defer registeredMu.Unlock()
	key, typ := registeredKey{db: sqlDB, table: table, store: store}, reflect.TypeOf(v)
	if other, ok := registered[key]; ok && other != typ {
		return errors.Errorf("store [%s] in [%s] is used by both %v and %v", store, table, other, typ)
	}
	registered[key] = typ
	return nil
}

// readVersion returns the store's recorded version and readable_by, 0 if the
// versions table or the row does not exist. It returns ErrSchemaTooNew if
// readable_by is above latest.
func readVersion(ctx context.Context, q Execer, d Dialect, table, store string, latest int) (version, readableBy int, err error) {
	ok, err := tableExists(ctx, q, d, table)
	if err != nil {
		return 0, 0, errors.Wrapf(err, "store [%s]: failed to look up [%s]", store, table)
	}
	if !ok {
		return 0, 0, nil
	}
	return readRow(ctx, q, table, store, latest)
}

// tableExists reports whether table exists.
func tableExists(ctx context.Context, q Execer, d Dialect, table string) (bool, error) {
	exists := "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = $1)"
	if d == Postgres {
		exists = "SELECT to_regclass($1) IS NOT NULL"
	}
	var ok bool
	err := q.QueryRowContext(ctx, exists, table).Scan(&ok)
	return ok, err
}

// readRow is readVersion for a versions table that exists.
func readRow(ctx context.Context, q Execer, table, store string, latest int) (version, readableBy int, err error) {
	err = q.QueryRowContext(ctx, "SELECT version, readable_by FROM "+table+" WHERE store = $1", store).Scan(&version, &readableBy) //nolint:gosec // table name comes from configuration, not user input
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, errors.Wrapf(err, "store [%s]: failed to read [%s]", store, table)
	}
	if version < 0 || readableBy < 0 || readableBy > version {
		return 0, 0, errors.Errorf("store [%s]: invalid row in [%s]: version %d, readable_by %d", store, table, version, readableBy)
	}
	if readableBy > latest {
		return 0, 0, errors.Wrapf(ErrSchemaTooNew, "store [%s] needs version %d, binary knows %d", store, readableBy, latest)
	}
	return version, readableBy, nil
}

// apply runs applyStep in a transaction of its own on conn. SQLite uses BEGIN
// IMMEDIATE so the transaction holds the write lock from the start and cannot
// fail on upgrading a read lock.
func apply(ctx context.Context, conn *sql.Conn, d Dialect, table, openers, store string, s Step, latest int, contract, fresh bool) (err error) {
	begin := "BEGIN"
	if d == SQLite {
		begin = "BEGIN IMMEDIATE"
	}
	if _, err := conn.ExecContext(ctx, begin); err != nil {
		return errors.Wrapf(err, "store [%s]: failed to begin step %d [%s]", store, s.Version, s.Name)
	}
	defer func() { err = finish(ctx, conn, err) }()
	return applyStep(ctx, conn, d, table, openers, store, s, latest, contract, fresh)
}

// finish commits the transaction open on conn if err is nil, and rolls it back
// if err is set or the commit fails. It discards conn if the rollback fails,
// and returns err or the commit's error.
func finish(ctx context.Context, conn *sql.Conn, err error) error {
	if err == nil {
		_, err = conn.ExecContext(ctx, "COMMIT")
	}
	if err != nil {
		if _, rbErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); rbErr != nil {
			discard(conn)
		}
	}
	return err
}

// applyStep runs s and records it, in the transaction open on conn. It returns
// errAppliedMeanwhile, having written nothing, if the row shows that another
// migrator applied s. A contract step first checks the openers table and raises
// readable_by with the version. A contract step returns errHeldBack, having
// written nothing, unless contract is set or the store is fresh. On a fresh
// store without contract it also returns errHeldBack instead of ErrOlderOpener:
// another binary created the store meanwhile, and it must not make this node
// fail to start.
func applyStep(ctx context.Context, conn *sql.Conn, d Dialect, table, openers, store string, s Step, latest int, contract, fresh bool) error {
	version, readableBy, err := readRow(ctx, conn, table, store, latest)
	if err != nil {
		return err
	}
	if version >= s.Version {
		return errAppliedMeanwhile
	}
	if s.Contract {
		if !contract && !fresh {
			return errHeldBack
		}
		if d == Postgres {
			// Until the step commits, an open that records itself waits.
			if _, err := conn.ExecContext(ctx, "LOCK TABLE "+openers+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return errors.Wrapf(err, "store [%s]: failed to lock [%s] for contract step %d [%s]", store, openers, s.Version, s.Name)
			}
		}
		if err := checkOpeners(ctx, conn, d, openers, store, s); err != nil {
			if !contract && errors.Is(err, ErrOlderOpener) {
				return errHeldBack
			}
			return err
		}
		readableBy = s.Version
	}
	logger.Infof("store [%s]: running schema step %d [%s]", store, s.Version, s.Name)
	for _, stmt := range s.SQL {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return errors.Wrapf(err, "store [%s]: step %d [%s] failed", store, s.Version, s.Name)
		}
	}
	if s.Go != nil {
		if err := s.Go(ctx, conn); err != nil {
			return errors.Wrapf(err, "store [%s]: step %d [%s] failed", store, s.Version, s.Name)
		}
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(upsertVersion, table, "$1", "$2", "$3"), store, s.Version, readableBy); err != nil { //nolint:gosec // table name comes from configuration, not user input
		return errors.Wrapf(err, "store [%s]: failed to record step %d [%s]", store, s.Version, s.Name)
	}
	return nil
}

// checkOpeners fails with ErrOlderOpener, naming each row, if the openers table
// records a binary that opens store and lacks the contract step s. A missing
// openers table records none. applyStep runs it in the step's transaction after
// locking the table; WithCheckOnly runs it without a lock, as a snapshot.
func checkOpeners(ctx context.Context, q Execer, d Dialect, openers, store string, s Step) error {
	ok, err := tableExists(ctx, q, d, openers)
	if err != nil {
		return errors.Wrapf(err, "store [%s]: failed to look up [%s]", store, openers)
	}
	if !ok {
		return nil
	}
	rows, err := q.QueryContext(ctx, "SELECT node, highest_step, opened_at FROM "+openers+" WHERE store = $1 AND highest_step < $2 ORDER BY node, highest_step", store, s.Version) //nolint:gosec // table name comes from configuration, not user input
	if err != nil {
		return errors.Wrapf(err, "store [%s]: failed to read [%s]", store, openers)
	}
	defer func() { _ = rows.Close() }()
	var older []string
	for rows.Next() {
		var (
			node    string
			highest int
			at      time.Time
		)
		if err := rows.Scan(&node, &highest, &at); err != nil {
			return errors.Wrapf(err, "store [%s]: failed to read [%s]", store, openers)
		}
		older = append(older, fmt.Sprintf("node [%s] knows step %d, last opened %s UTC", node, highest, at.Format(time.DateTime)))
	}
	if err := rows.Err(); err != nil {
		return errors.Wrapf(err, "store [%s]: failed to read [%s]", store, openers)
	}
	if len(older) > 0 {
		return errors.Wrapf(ErrOlderOpener, "store [%s]: contract step %d [%s] is blocked: %s; the rows stay after an upgrade, so once no replica of a node runs such a binary, run node migrate --contract --forget-opener <node>", store, s.Version, s.Name, strings.Join(older, "; "))
	}
	return nil
}

// lock takes the Postgres advisory lock for table on conn, polling until it is
// granted, ctx ends, or timeout (if positive) elapses. pg_try_advisory_lock
// never waits inside the server, so lock_timeout and statement_timeout do not
// apply to the wait.
func lock(ctx context.Context, conn *sql.Conn, table, store string, timeout time.Duration) (unlock func(), err error) {
	key := lockKey(table)
	start, lastLog := time.Now(), time.Now()
	for {
		var ok bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&ok); err != nil {
			discard(conn) // the server may have granted the lock before the error
			return nil, errors.Wrapf(err, "store [%s]: failed to lock [%s]", store, table)
		}
		if ok {
			break
		}
		if timeout > 0 && time.Since(start) >= timeout {
			return nil, errors.Errorf("store [%s]: migration lock on [%s] not granted within %s; held by %s", store, table, timeout, lockHolder(ctx, conn, key))
		}
		if time.Since(lastLog) >= lockLogInterval {
			logger.Infof("store [%s]: waiting %s for the migration lock on [%s], held by %s", store, time.Since(start).Round(time.Second), table, lockHolder(ctx, conn, key))
			lastLog = time.Now()
		}
		select {
		case <-ctx.Done():
			return nil, errors.Wrapf(ctx.Err(), "store [%s]: waiting for migration lock on [%s]", store, table)
		case <-time.After(lockPollInterval):
		}
	}
	return func() {
		// Unlock even when ctx is done, so the connection can return to the pool.
		if _, err := conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", key); err != nil {
			discard(conn)
		}
	}, nil
}

// lockHolder describes the session holding the advisory lock key in the current
// database, for logs and errors. A bigint advisory key is split into classid
// (high 32 bits) and objid (low 32 bits) with objsubid 1. pg_stat_activity hides
// the state and statement start of another role's session unless the reader has
// pg_read_all_stats; they are then reported as unknown.
func lockHolder(ctx context.Context, conn *sql.Conn, key int64) string {
	var (
		pid                int
		app, state, runFor sql.NullString
	)
	err := conn.QueryRowContext(ctx, `SELECT a.pid, a.application_name, a.state, (clock_timestamp() - a.query_start)::text
		FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1
		  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND l.classid::bigint = $1 AND l.objid::bigint = $2`,
		int64(uint64(key)>>32), int64(uint32(key))).Scan(&pid, &app, &state, &runFor) //nolint:gosec // splitting the key into its two unsigned halves
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "no session (just released)"
		}
		return fmt.Sprintf("an unknown session (%v)", err)
	}
	unknown := func(v sql.NullString) string {
		if v.Valid {
			return v.String
		}
		return "unknown"
	}
	return fmt.Sprintf("pid %d (application_name [%s], state %s, statement running for %s)", pid, app.String, unknown(state), unknown(runFor))
}

// lockKey derives the advisory lock key from the versions table name, so
// migrators of one prefix exclude each other and other prefixes do not wait.
func lockKey(table string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(table))
	return int64(h.Sum64()) //nolint:gosec // any 64-bit value is a valid lock key
}

// discard makes the pool close conn instead of reusing it, so a connection
// left inside a transaction or holding a lock never serves another caller.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}
