/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// Defaults of the connection pools of a persistence whose options leave them unset.
const (
	DefaultMaxIdleConns = 2
	DefaultMaxIdleTime  = time.Minute
)

// RWDB holds the connection pools of a persistence. Persistences that share a
// data source share the pools.
type RWDB struct {
	ReadDB  *sql.DB
	WriteDB *sql.DB
	// QueryTimeout bounds each statement of the stores built from this RWDB; zero
	// adds no deadline. It belongs to one persistence, so a DBProvider leaves it
	// zero and NewPersistence sets it on a copy.
	QueryTimeout time.Duration
}

// DBObject is a store that creates its own schema.
type DBObject interface {
	CreateSchema(ctx context.Context) error
}

// Close closes readDB and writeDB, once if they are the same pool.
func Close(readDB, writeDB *sql.DB) error {
	if readDB == writeDB {
		return readDB.Close()
	}
	return errors.Join(readDB.Close(), writeDB.Close())
}
