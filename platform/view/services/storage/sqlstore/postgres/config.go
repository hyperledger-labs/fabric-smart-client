/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"time"

	isqlstore "github.com/hyperledger-labs/fabric-smart-client/internal/view/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// Config is the Postgres persistence configuration read from the persistence opts.
type Config struct {
	// TablePrefix is the prefix of the names of the persistence's tables; empty means "fsc".
	// See [sqlstore.NewTableName].
	TablePrefix string
	// DataSource is the Postgres connection string. It is required; with TLS enabled and an
	// SSLMode other than disable, [ConfigReader.GetOpts] replaces it with the name of the
	// registered TLS connection.
	DataSource string
	// MaxOpenConns is the maximum number of open connections of the pool; zero means no limit.
	MaxOpenConns int
	// MaxIdleConns is the maximum number of idle connections of the pool; nil means
	// [sqlstore.DefaultMaxIdleConns].
	MaxIdleConns *int
	// MaxIdleTime is how long a connection may stay idle before the pool closes it; nil
	// means [sqlstore.DefaultMaxIdleTime].
	MaxIdleTime *time.Duration
	// SkipCreateTable makes opening a store run no schema step; a store with steps
	// pending then fails to open with [migrate.ErrPending].
	SkipCreateTable bool
	// TableNameParams are the naming parameters of the store's tables. They are not read
	// from the configuration: [ConfigReader.GetOpts] sets them to its params.
	TableNameParams []string
	// TLSConfig is the TLS configuration under the tls key; nil, like Enabled false, leaves
	// TLS to the sslmode of DataSource.
	TLSConfig *TLSConfig `yaml:"tls" mapstructure:"tls"`
	// StartupConnectTimeout bounds how long opening the database waits for it to become
	// reachable; zero or negative means DefaultStartupConnectTimeout.
	StartupConnectTimeout time.Duration
	// QueryTimeout bounds each statement, and each write transaction as a whole;
	// zero adds no deadline.
	QueryTimeout time.Duration
}

// Opts returns the connection options for [Open]. c must have MaxIdleConns and
// MaxIdleTime set, as [ConfigReader.GetOpts] leaves it; otherwise Opts panics.
func (c *Config) Opts() Opts {
	return Opts{
		DataSource:            c.DataSource,
		MaxOpenConns:          c.MaxOpenConns,
		MaxIdleConns:          *c.MaxIdleConns,
		MaxIdleTime:           *c.MaxIdleTime,
		TablePrefix:           c.TablePrefix,
		TableNameParams:       c.TableNameParams,
		StartupConnectTimeout: c.StartupConnectTimeout,
	}
}

// NewConfigReader returns a ConfigReader over persistences, which
// [driver.NewPersistences] builds from the node configuration. persistences
// must not be nil.
func NewConfigReader(persistences *driver.Persistences) *ConfigReader {
	return &ConfigReader{persistences: persistences}
}

// ConfigReader reads the configuration of Postgres persistences.
type ConfigReader struct {
	persistences *driver.Persistences
}

// MigrateOptions returns the node-wide migrate options of its persistences: the
// node's FSC id (fsc.id), which every open records in the openers table, and the
// migration lock timeout (fsc.storage.migrationLockTimeout). Add
// [migrate.WithCheckOnly] for a persistence that sets SkipCreateTable. It fails
// if the timeout is negative or a key does not decode.
func (r *ConfigReader) MigrateOptions() ([]migrate.Option, error) {
	return isqlstore.MigrateOptions(r.persistences)
}

// GetOpts returns the configuration of the persistence name, with its tables
// named after params. It fails if DataSource is empty or QueryTimeout is
// invalid, and sets unset MaxIdleConns and MaxIdleTime to the pool defaults. With TLS enabled, it registers the TLS
// configuration and points DataSource at it.
func (r *ConfigReader) GetOpts(name driver.PersistenceName, params ...string) (*Config, error) {
	o := &Config{}
	if err := r.persistences.UnmarshalDriverOpts(name, o); err != nil {
		return nil, err
	}
	if len(o.DataSource) == 0 {
		return nil, errors.New("missing data source")
	}
	if err := sqlstore.QueryTimeout(o.QueryTimeout).Validate(); err != nil {
		return nil, errors.WithMessagef(err, "persistence [%s]", name)
	}
	if o.MaxIdleConns == nil {
		o.MaxIdleConns = new(sqlstore.DefaultMaxIdleConns)
	}
	if o.MaxIdleTime == nil {
		o.MaxIdleTime = new(sqlstore.DefaultMaxIdleTime)
	}
	o.TableNameParams = params

	if o.TLSConfig != nil && o.TLSConfig.Enabled {
		registeredConnStr, err := RegisterTLSConnection(o.DataSource, *o.TLSConfig)
		if err != nil {
			return nil, errors.Wrap(err, "failed to register TLS connection config")
		}
		o.DataSource = registeredConnStr
	}

	return o, nil
}
