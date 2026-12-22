/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver holds the storage contracts: the stores and their drivers, the
// key-value store, pagination, isolation levels and the errors store drivers
// return, and the key and value types of the stored state.
//
// It also holds what a store driver builds on: the paginations (NewNoPagination,
// NewEmptyPagination, NewOffsetPagination), NewPageIterator and PageWindow for reading
// a page, the composite keys (CreateCompositeKey, SplitCompositeKey and the range
// of a partial key), and ValidateNs for namespaces.
//
// Code outside FSC may implement the interfaces of this package, so they never gain methods;
// a new capability comes as a new interface. An interface that FSC implements and applications
// only call says so in its doc, and may gain methods in a minor release.
package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var (
	// ErrUniqueKeyViolation happens when we try to insert a record with a conflicting unique key (e.g. replicas)
	ErrUniqueKeyViolation = errors.New("unique key violation")
	// ErrDeadlock happens when two transactions are taking place at the same time and interact with the same rows
	ErrDeadlock = errors.New("deadlock detected")
	// ErrBusy means the database rejected or cancelled the statement because of a
	// concurrent transaction, such as a write lock held by another connection or a
	// read snapshot made stale by another commit, or because a server-side limit
	// such as Postgres' statement_timeout or lock_timeout expired. Re-running the
	// statement or transaction may succeed.
	ErrBusy = errors.New("sql is busy")
	// ErrConnectionLost means the connection to the database broke or could not be
	// opened: a dropped socket, a server shutdown or restart, a primary failover.
	// The statement may or may not have been applied, so it is retryable only
	// where repeating it is idempotent. database/sql opens a fresh connection on
	// the next query.
	ErrConnectionLost = errors.New("database connection lost")
	// ErrBindingRefused means a binding store refused to bind an identity as an ephemeral
	// because it is a known long-term identity, so binding it would redirect it to another
	// party.
	ErrBindingRefused = errors.New("binding refused")
	// ErrConflict means a write-once store already holds a different value under
	// the key being written. The stored value is kept. Writing the value already
	// stored is not a conflict.
	ErrConflict = errors.New("store conflict")
)

// UnversionedRead is a key and the value stored under it, without a version.
type UnversionedRead struct {
	// Key is the key read.
	Key PKey
	// Raw is the value stored under Key.
	Raw RawValue
}

// IsolationLevel is the isolation level of a database transaction. A driver
// returns an error for a level its database does not run: the SQLite and memory
// drivers accept LevelDefault and LevelSerializable, and the Postgres driver every
// level except LevelWriteCommitted and LevelLinearizable.
type IsolationLevel int

const (
	// LevelDefault is the default isolation level of the database.
	LevelDefault IsolationLevel = iota
	// LevelReadUncommitted is the READ UNCOMMITTED isolation level.
	LevelReadUncommitted
	// LevelReadCommitted is the READ COMMITTED isolation level.
	LevelReadCommitted
	// LevelWriteCommitted is the WRITE COMMITTED isolation level.
	LevelWriteCommitted
	// LevelRepeatableRead is the REPEATABLE READ isolation level.
	LevelRepeatableRead
	// LevelSnapshot is the SNAPSHOT isolation level.
	LevelSnapshot
	// LevelSerializable is the SERIALIZABLE isolation level.
	LevelSerializable
	// LevelLinearizable is the LINEARIZABLE isolation level.
	LevelLinearizable
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/error_wrapper.go -fake-name SQLErrorWrapper . SQLErrorWrapper

// SQLErrorWrapper wraps driver-specific SQL errors into the common errors defined in this package.
type SQLErrorWrapper interface {
	// WrapError returns an error wrapping the error of this package that the
	// given error maps to, such as [ErrUniqueKeyViolation], or the given error
	// unchanged if it maps to none.
	WrapError(error) error
}

// KeyRange is the range of keys [Start, End) of a range read. A zero Start reads from the
// first key, a zero End to the last one.
type KeyRange struct {
	// Start is the first key of the range, included.
	Start PKey
	// End is the key the range stops before, excluded.
	End PKey
}

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/key_value_store.go -fake-name KeyValueStore . KeyValueStore

// KeyValueStore models a key-value storage place
type KeyValueStore interface {
	// SetState stores value under key in namespace. An empty value deletes the key, as
	// PutState does in Fabric chaincode.
	SetState(ctx context.Context, namespace Namespace, key PKey, value RawValue) error
	// GetState returns the value stored under key in namespace. It returns nil and no
	// error if the key is not set.
	GetState(ctx context.Context, namespace Namespace, key PKey) (RawValue, error)
	// DeleteState deletes key from namespace.
	DeleteState(ctx context.Context, namespace Namespace, key PKey) error
	// GetStateRangeScanIterator returns an iterator over the key-values of namespace whose keys
	// fall in r, sorted by key. A zero KeyRange scans the whole namespace, which should be used
	// judiciously for performance reasons.
	GetStateRangeScanIterator(ctx context.Context, namespace Namespace, r KeyRange) (iterators.Iterator[*UnversionedRead], error)
	// GetStateSetIterator returns an iterator that contains all the values for the passed keys.
	// The order is not respected.
	GetStateSetIterator(ctx context.Context, ns Namespace, keys ...PKey) (iterators.Iterator[*UnversionedRead], error)
	// Close closes this persistence instance
	Close() error
}

// PersistenceName is the key of a persistence configuration in the core.yaml under fsc.persistences.
// Each store has a property "persistence" that references a persistence config by its name.
// An empty name refers to the "default" persistence config.
type PersistenceName string

// PersistenceConfig reads the section under fsc.persistences in the core.yaml
//
// Implemented by FSC only; methods may be added in minor releases.
type PersistenceConfig interface {
	// GetDriverType returns the persistence type (memory, postgres, sqlite) of a specific persistence config.
	// Corresponds to fsc.persistences.{{persistence_name}}.type.
	// It returns an error if a non-empty name has no config or if the config sets no type.
	// It returns an empty type only for an empty name when no default config is defined.
	GetDriverType(PersistenceName) (PersistenceType, error)

	// UnmarshalDriverOpts retrieves the persistence options of a specific persistence config
	// The actual options may vary depending on the persistence type
	// Corresponds to fsc.persistences.{{persistence_name}}.opts
	UnmarshalDriverOpts(name PersistenceName, v any) error
}

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/storage_config.go -fake-name StorageConfig . Config

// Config provides access to the underlying configuration
//
// Implemented by FSC only; methods may be added in minor releases.
type Config interface {
	// IsSet checks to see if the key has been set in any of the data locations
	IsSet(key string) bool
	// UnmarshalKey takes the value corresponding to the passed key and unmarshals it into the passed structure
	UnmarshalKey(key string, rawVal any) error
}

// PersistenceType is the type of a persistence, such as memory, sqlite or
// postgres: the value of fsc.persistences.<name>.type.
type PersistenceType string

// NamedDriver is a driver D registered for the persistences of type Name.
type NamedDriver[D any] = vdriver.NamedDriver[PersistenceType, D]

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/storage_driver.go -fake-name StorageDriver . Driver

// Driver opens the stores of the persistences of its type.
type Driver interface {
	// NewKVS returns the KeyValueStore spec names.
	NewKVS(ctx context.Context, spec StoreSpec) (KeyValueStore, error)
	// NewBinding returns the BindingStore spec names.
	NewBinding(ctx context.Context, spec StoreSpec) (BindingStore, error)
	// NewSignerInfo returns the SignerInfoStore spec names.
	NewSignerInfo(ctx context.Context, spec StoreSpec) (SignerInfoStore, error)
	// NewAuditInfo returns the AuditInfoStore spec names.
	NewAuditInfo(ctx context.Context, spec StoreSpec) (AuditInfoStore, error)
}

// StoreSpec names the store a [Driver] opens.
type StoreSpec struct {
	// Persistence is the configuration under fsc.persistences the store reads. Empty selects
	// the default persistence.
	Persistence PersistenceName
	// Scope keeps apart stores that share a persistence. The SQL drivers, and the memory
	// driver, whose one in-memory database is shared by every node in the process, add the
	// scope to the table names, so different scopes give different tables, with two
	// exceptions: table names ignore letter case, so scopes that differ only in case share
	// their tables, and Postgres cuts names after 63 bytes, so long scopes that agree in
	// their first bytes can share them too. A part may hold letters, digits, '-' and '.';
	// a part that holds '_' or any other character fails the open. Empty is the unscoped
	// store.
	Scope []string
}
