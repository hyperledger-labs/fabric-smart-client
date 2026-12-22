/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"
	"time"
)

// Defaults of the connection pools of a persistence whose options leave them unset.
const (
	DefaultMaxIdleConns = 2
	DefaultMaxIdleTime  = time.Minute
)

// RWDB holds the connection pools of a persistence. Persistences that share a
// data source share the pools.
type RWDB struct {
	// ReadDB is the pool for reads. On Postgres it is the same pool as WriteDB.
	ReadDB *sql.DB
	// WriteDB is the pool for writes and schema steps. On SQLite it holds one connection.
	WriteDB *sql.DB
	// QueryTimeout bounds each statement of the stores built from this RWDB; zero
	// adds no deadline. It belongs to one persistence, so a DBProvider leaves it
	// zero and NewPersistence sets it on a copy.
	QueryTimeout time.Duration
}

// DBObject is a store that creates its own schema.
type DBObject interface {
	// CreateSchema creates the store's tables and indexes under ctx.
	CreateSchema(ctx context.Context) error
}
