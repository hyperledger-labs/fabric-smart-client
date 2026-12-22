/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"regexp"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// DefaultPersistence is the persistence an empty persistence name refers to.
const DefaultPersistence PersistenceName = "default"

// validPersistenceName matches the names a block under fsc.persistences can have. Rejecting
// anything else catches a dataSource placed where a name belongs, directly or through a
// file: reference, before an error message prints it.
var validPersistenceName = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)

// GetPersistenceName returns the persistence name configured under prefix. An unset key returns
// an empty name, which selects the default persistence. It returns an error if cs cannot read
// the value as a string (the node's configuration reads a number as its digits and a bool as
// "1" or "0"), or if it contains a character other than a letter, digit, '_' or '-'. Neither
// error includes the configured value, since a misplaced value is often a dataSource with a
// password.
func GetPersistenceName(cs Config, prefix string) (PersistenceName, error) {
	var persistence PersistenceName
	if err := cs.UnmarshalKey(prefix, &persistence); err != nil {
		return "", errors.Wrapf(err, "failed to unmarshal persistence name for key [%s]", prefix)
	}
	if !validPersistenceName.MatchString(string(persistence)) {
		return "", errors.Errorf("value of [%s] is not a valid persistence name: use only letters, digits, '_' and '-'", prefix)
	}
	return persistence, nil
}

// Persistences resolves the persistence configurations defined under fsc.persistences.
// It implements [PersistenceConfig].
type Persistences struct {
	configProvider Config
}

// NewPersistences returns the Persistences defined in configProvider.
func NewPersistences(configProvider Config) *Persistences {
	return &Persistences{configProvider: configProvider}
}

// GetDriverType returns the type configured under fsc.persistences.<name>.type. An empty name
// refers to the default persistence. It returns an empty type and no error only when name is
// empty and no default persistence is defined, leaving the fallback to the caller. It returns
// an error when a non-empty name has no block under fsc.persistences, or when the referenced
// block does not set a type, so that a misspelled name or key is reported instead of being
// mistaken for an unconfigured store.
func (p *Persistences) GetDriverType(name PersistenceName) (PersistenceType, error) {
	key := persistenceKey(name)
	if !p.configProvider.IsSet(key) {
		if len(name) == 0 {
			return "", nil
		}
		return "", errors.Errorf("persistence [%s] is not defined under fsc.persistences", name)
	}
	var d PersistenceType
	if err := p.configProvider.UnmarshalKey(key+".type", &d); err != nil {
		return "", errors.Wrapf(err, "failed to unmarshal %s.type", key)
	}
	if len(d) == 0 {
		return "", errors.Errorf("%s.type is not set", key)
	}
	return d, nil
}

// UnmarshalKey unmarshals the value of any configuration key, such as fsc.id, into v.
func (p *Persistences) UnmarshalKey(key string, v any) error {
	return p.configProvider.UnmarshalKey(key, v)
}

// UnmarshalDriverOpts unmarshals the opts of the persistence name, fsc.persistences.<name>.opts,
// into v; an empty name selects DefaultPersistence.
func (p *Persistences) UnmarshalDriverOpts(name PersistenceName, v any) error {
	return p.configProvider.UnmarshalKey(persistenceKey(name)+".opts", v)
}

// persistenceKey returns the configuration key of the named persistence block, mapping an
// empty name to DefaultPersistence.
func persistenceKey(name PersistenceName) string {
	if len(name) == 0 {
		name = DefaultPersistence
	}
	return "fsc.persistences." + string(name)
}
