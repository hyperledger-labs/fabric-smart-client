/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common

import (
	"regexp"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

const (
	DefaultMaxIdleConns                          = 2
	DefaultMaxIdleTime                           = time.Minute
	DefaultPersistence  dbdriver.PersistenceName = "default"
)

//go:generate counterfeiter -header ../../../../../../scripts/mock-header.txt -o mock/config_provider.go -fake-name ConfigProvider . ConfigProvider

type ConfigProvider interface {
	// IsSet checks to see if the key has been set in any of the data locations
	IsSet(key string) bool
	// UnmarshalKey takes the value corresponding to the passed key and unmarshals it into the passed structure
	UnmarshalKey(key string, rawVal any) error
}

// validPersistenceName matches the names a block under fsc.persistences can have. Rejecting
// anything else catches a dataSource placed where a name belongs, directly or through a
// file: reference, before an error message prints it.
var validPersistenceName = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)

// GetPersistenceName returns the persistence name configured under prefix. An unset key returns
// an empty name, which selects the default persistence. It returns an error if the value is not
// a string, or if it contains a character other than a letter, digit, '_' or '-'. Neither error
// includes the configured value, since a misplaced value is often a dataSource with a password.
func GetPersistenceName(cs ConfigProvider, prefix string) (dbdriver.PersistenceName, error) {
	var persistence dbdriver.PersistenceName
	if err := cs.UnmarshalKey(prefix, &persistence); err != nil {
		return "", errors.Wrapf(err, "failed to unmarshal persistence name for key [%s]", prefix)
	}
	if !validPersistenceName.MatchString(string(persistence)) {
		return "", errors.Errorf("value of [%s] is not a valid persistence name: use only letters, digits, '_' and '-'", prefix)
	}
	return persistence, nil
}

// Config resolves the persistence configurations defined under fsc.persistences.
type Config struct {
	configProvider ConfigProvider
}

func NewConfig(configProvider ConfigProvider) *Config {
	return &Config{configProvider: configProvider}
}

// GetDriverType returns the type configured under fsc.persistences.<name>.type. An empty name
// refers to the default persistence. It returns an empty type and no error only when name is
// empty and no default persistence is defined, leaving the fallback to the caller. It returns
// an error when a non-empty name has no block under fsc.persistences, or when the referenced
// block does not set a type, so that a misspelled name or key is reported instead of being
// mistaken for an unconfigured store.
func (c *Config) GetDriverType(name dbdriver.PersistenceName) (driver.PersistenceType, error) {
	key := persistenceKey(name)
	if !c.configProvider.IsSet(key) {
		if len(name) == 0 {
			return "", nil
		}
		return "", errors.Errorf("persistence [%s] is not defined under fsc.persistences", name)
	}
	var d driver.PersistenceType
	if err := c.configProvider.UnmarshalKey(key+".type", &d); err != nil {
		return "", errors.Wrapf(err, "failed to unmarshal %s.type", key)
	}
	if len(d) == 0 {
		return "", errors.Errorf("%s.type is not set", key)
	}
	return d, nil
}

// UnmarshalKey unmarshals the value of any configuration key, such as fsc.id, into v.
func (c *Config) UnmarshalKey(key string, v any) error {
	return c.configProvider.UnmarshalKey(key, v)
}

func (c *Config) UnmarshalDriverOpts(name dbdriver.PersistenceName, v any) error {
	return c.configProvider.UnmarshalKey(persistenceKey(name)+".opts", v)
}

// persistenceKey returns the configuration key of the named persistence block, mapping an
// empty name to DefaultPersistence.
func persistenceKey(name dbdriver.PersistenceName) string {
	if len(name) == 0 {
		name = DefaultPersistence
	}
	return "fsc.persistences." + string(name)
}
