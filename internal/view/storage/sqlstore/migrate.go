/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// migrationLockTimeoutKey bounds how long a node waits for the Postgres
// migration lock; unset or zero waits without limit. See migrate.WithLockTimeout.
const migrationLockTimeoutKey = "fsc.storage.migrationLockTimeout"

// NodeConfig is the node-wide configuration MigrateOptions reads.
type NodeConfig interface {
	// UnmarshalKey decodes the configuration value under key into rawVal.
	UnmarshalKey(key string, rawVal any) error
}

// MigrateOptions returns the migrate options of a SQL persistence: the node's
// FSC id (fsc.id) for the openers table, the lock timeout under
// migrationLockTimeoutKey. A driver adds migrate.WithCheckOnly for a persistence
// that sets SkipCreateTable.
func MigrateOptions(c NodeConfig) ([]migrate.Option, error) {
	var (
		id      string
		timeout time.Duration
	)
	if err := c.UnmarshalKey(config.IDKey, &id); err != nil {
		return nil, errors.Wrap(err, "failed to read fsc.id")
	}
	if err := c.UnmarshalKey(migrationLockTimeoutKey, &timeout); err != nil {
		return nil, errors.Wrapf(err, "failed to read %s", migrationLockTimeoutKey)
	}
	if timeout < 0 {
		return nil, errors.Errorf("%s must not be negative, got %s", migrationLockTimeoutKey, timeout)
	}
	return []migrate.Option{migrate.WithNode(id), migrate.WithLockTimeout(timeout)}, nil
}
