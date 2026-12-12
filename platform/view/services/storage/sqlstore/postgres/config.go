/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package postgres

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// config models the DB configuration: the opts of each persistence, and the
// node-wide keys that sqlstore.MigrateOptions reads.
type config interface {
	UnmarshalDriverOpts(name driver.PersistenceName, v any) error
	sqlstore.NodeConfig
}

// Config is the Postgres persistence configuration read from the persistence opts.
type Config struct {
	TablePrefix     string
	DataSource      string
	MaxOpenConns    int
	MaxIdleConns    *int
	MaxIdleTime     *time.Duration
	SkipCreateTable bool
	TableNameParams []string
	TLSConfig       *TLSConfig `yaml:"tls" mapstructure:"tls"`
	// StartupConnectTimeout bounds how long opening the database waits for it to become
	// reachable; zero or negative means DefaultStartupConnectTimeout.
	StartupConnectTimeout time.Duration
	// QueryTimeout bounds each statement, and each write transaction as a whole;
	// zero adds no deadline.
	QueryTimeout time.Duration
}

// Opts returns the connection options for Open. c must come from ConfigReader.GetOpts,
// which fills in the pool defaults.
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

// NewConfigReader returns a ConfigReader over config.
func NewConfigReader(config config) *ConfigReader {
	return &ConfigReader{config: config}
}

// ConfigReader reads the configuration of Postgres persistences.
type ConfigReader struct {
	config config
}

// MigrateOptions returns the node-wide migrate options of its persistences; see
// sqlstore.MigrateOptions.
func (r *ConfigReader) MigrateOptions() ([]migrate.Option, error) {
	return sqlstore.MigrateOptions(r.config)
}

// GetOpts returns the configuration of the persistence name, with its tables
// named after params. It fails if DataSource is empty or QueryTimeout is
// invalid, and sets unset MaxIdleConns and MaxIdleTime to the pool defaults. With TLS enabled, it registers the TLS
// configuration and points DataSource at it.
func (r *ConfigReader) GetOpts(name driver.PersistenceName, params ...string) (*Config, error) {
	o := &Config{}
	if err := r.config.UnmarshalDriverOpts(name, o); err != nil {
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
