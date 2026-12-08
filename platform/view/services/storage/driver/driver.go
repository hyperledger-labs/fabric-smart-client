/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver holds the storage contracts: the stores and their drivers, the
// key-value store, pagination, isolation levels and the errors store drivers
// return, and the key, value and transaction types stores are keyed by.
package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/iterators"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var (
	// UniqueKeyViolation happens when we try to insert a record with a conflicting unique key (e.g. replicas)
	//nolint:revive // error-naming: renaming this exported error var to the ErrFoo form is an API break; see follow-up
	UniqueKeyViolation = errors.New("unique key violation")
	// DeadlockDetected happens when two transactions are taking place at the same time and interact with the same rows
	//nolint:revive // error-naming: renaming this exported error var to the ErrFoo form is an API break; see follow-up
	DeadlockDetected = errors.New("deadlock detected")
	// SqlBusy means the database rejected or cancelled the statement because of a
	// concurrent transaction, such as a write lock held by another connection or a
	// read snapshot made stale by another commit, or because a server-side limit
	// such as Postgres' statement_timeout or lock_timeout expired. Re-running the
	// statement or transaction may succeed.
	//nolint:revive // var-naming: renaming this exported error var is an API break; see follow-up
	SqlBusy = errors.New("sql is busy")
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
	Key PKey
	Raw RawValue
}

type UnversionedValue = RawValue

// IsolationLevel is the isolation level of a database transaction.
type IsolationLevel int

const (
	LevelDefault IsolationLevel = iota
	LevelReadUncommitted
	LevelReadCommitted
	LevelWriteCommitted
	LevelRepeatableRead
	LevelSnapshot
	LevelSerializable
	LevelLinearizable
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o mock/error_wrapper.go -fake-name SQLErrorWrapper . SQLErrorWrapper

// SQLErrorWrapper wraps driver-specific SQL errors into the common errors defined in this package.
type SQLErrorWrapper interface {
	WrapError(error) error
}

// KeyValueStore models a key-value storage place
type KeyValueStore interface {
	// SetState sets the given value for the given namespace, key, and version
	SetState(ctx context.Context, namespace Namespace, key PKey, value UnversionedValue) error
	// SetStates sets the given values for the given namespace, key, and version
	SetStates(ctx context.Context, namespace Namespace, kvs map[PKey]UnversionedValue) map[PKey]error
	// GetState gets the value and version for given namespace and key
	GetState(ctx context.Context, namespace Namespace, key PKey) (UnversionedValue, error)
	// DeleteState deletes the given namespace and key
	DeleteState(ctx context.Context, namespace Namespace, key PKey) error
	// DeleteStates deletes the given namespace and keys
	DeleteStates(ctx context.Context, namespace Namespace, keys ...PKey) map[PKey]error
	// GetStateRangeScanIterator returns an iterator that contains all the key-values between given key ranges.
	// startKey is included in the results and endKey is excluded. An empty startKey refers to the first available key
	// and an empty endKey refers to the last available key. For scanning all the keys, both the startKey and the endKey
	// can be supplied as empty strings. However, a full scan should be used judiciously for performance reasons.
	GetStateRangeScanIterator(ctx context.Context, namespace Namespace, startKey, endKey PKey) (iterators.Iterator[*UnversionedRead], error)
	// GetStateSetIterator returns an iterator that contains all the values for the passed keys.
	// The order is not respected.
	GetStateSetIterator(ctx context.Context, ns Namespace, keys ...PKey) (iterators.Iterator[*UnversionedRead], error)
	// Close closes this persistence instance
	Close() error
	// BeginUpdate starts the session
	BeginUpdate() error
	// Commit commits the changes since BeginUpdate
	Commit() error
	// Discard discards the changes since BeginUpdate
	Discard() error
	// Stats returns driver specific statistics of the datastore
	Stats() any
}

// PersistenceName is the key of a persistence configuration in the core.yaml under fsc.persistences.
// Each store has a property "persistence" that references a persistence config by its name.
// An empty name refers to the "default" persistence config.
type PersistenceName string

// PersistenceConfig reads the section under fsc.persistences in the core.yaml
type PersistenceConfig interface {
	// GetDriverType returns the persistence type (memory, postgres, sqlite) of a specific persistence config.
	// Corresponds to fsc.persistences.{{persistence_name}}.type.
	// It returns an error if a non-empty name has no config or if the config sets no type.
	// It returns an empty type only for an empty name when no default config is defined.
	GetDriverType(PersistenceName) (driver.PersistenceType, error)

	// UnmarshalDriverOpts retrieves the persistence options of a specific persistence config
	// The actual options may vary depending on the persistence type
	// Corresponds to fsc.persistences.{{persistence_name}}.opts
	UnmarshalDriverOpts(name PersistenceName, v any) error
}

// Config provides access to the underlying configuration
type Config interface {
	// IsSet checks to see if the key has been set in any of the data locations
	IsSet(key string) bool
	// UnmarshalKey takes the value corresponding to the passed key and unmarshals it into the passed structure
	UnmarshalKey(key string, rawVal any) error
}

type NamedDriver = driver.NamedDriver[Driver]

type Driver interface {
	// NewKVS returns a new KeyValueStore for the passed data source and config
	NewKVS(PersistenceName, ...string) (KeyValueStore, error)
	// NewBinding returns a new BindingStore for the passed data source and config
	NewBinding(PersistenceName, ...string) (BindingStore, error)
	// NewSignerInfo returns a new SignerInfoStore for the passed data source and config
	NewSignerInfo(PersistenceName, ...string) (SignerInfoStore, error)
	// NewAuditInfo returns a new AuditInfoStore for the passed data source and config
	NewAuditInfo(PersistenceName, ...string) (AuditInfoStore, error)
}

// Change notifications. The stores of FSC send none; these types are for a store that
// implements them on its own, such as one built on Postgres LISTEN/NOTIFY.
type (
	// ColumnKey is the name of a column of a changed row.
	ColumnKey = string
	// TriggerCallback receives one change: the operation and the changed row's column
	// values by column name.
	TriggerCallback func(Operation, map[ColumnKey]string)
	// Operation is the kind of change a TriggerCallback receives.
	Operation int
)

// The operations a TriggerCallback receives. Unknown is a change the store could not
// classify.
const (
	Unknown Operation = iota
	Delete
	Insert
	Update
)
