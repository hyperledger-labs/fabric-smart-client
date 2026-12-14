/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package db

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
)

var (
	// validPart is a scope part before escaping: letters, digits, "-" and ".".
	validPart = regexp.MustCompile(`^[a-zA-Z0-9.-]*$`) // Thread safe
	// validStoreName is the name of a store, before its scope and prefix are added.
	validStoreName = regexp.MustCompile(`^[a-zA-Z_]+$`) // Thread safe
	// validName is a table name: it starts with a letter or "_".
	validName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`) // Thread safe
	escaper   = strings.NewReplacer("-", "_d", ".", "_f")
)

type TableNameCreator struct {
	formatterProvider lazy.Provider[string, *tableNameFormatter]
}

func NewTableNameCreator(defaultPrefix string) *TableNameCreator {
	return &TableNameCreator{formatterProvider: lazy.NewProvider(func(prefix string) (*tableNameFormatter, error) {
		if len(prefix) > 100 {
			return nil, errors.New("table prefix must be shorter than 100 characters")
		}
		if len(prefix) == 0 {
			prefix = defaultPrefix
		}
		if len(prefix) == 0 {
			return &tableNameFormatter{}, nil
		}

		if !validStoreName.MatchString(prefix) {
			return nil, errors.New("illegal character in table prefix, only letters and underscores allowed")
		}
		return &tableNameFormatter{prefix: strings.ToLower(prefix) + "_"}, nil
	})}
}

func (c *TableNameCreator) GetFormatter(prefix string) (*tableNameFormatter, error) {
	return c.formatterProvider.Get(prefix)
}

func (c *TableNameCreator) CreateTableName(tablePrefix, name string, params ...string) (string, error) {
	nc, err := c.formatterProvider.Get(tablePrefix)
	if err != nil {
		return "", err
	}

	return nc.Format(name, params...)
}

type tableNameFormatter struct {
	prefix string
}

// Format builds the table name for name, prefixed with the formatter's configured prefix and,
// when params are given, an identifier escaped from them so that different callers of the same
// name don't collide: each param is escaped on its own ("-" becomes "_d", "." becomes "_f") and
// the escaped params are joined with "__". name may hold letters and "_". A param may hold
// letters, digits, "-" and "."; one that holds "_" or any other character is rejected, so that
// two different params never give the same string. SQL table names ignore letter case, so
// params that differ only in case name the same table. The resulting table name must start
// with a letter or "_", which a prefix guarantees.
func (c *tableNameFormatter) Format(name string, params ...string) (string, error) {
	if !validStoreName.MatchString(name) {
		return "", errors.Errorf("invalid table name [%s]: only letters and underscores allowed", name)
	}
	if len(params) > 0 {
		escaped, err := escapeForTableName(params...)
		if err != nil {
			return "", errors.Wrapf(err, "failed to build table name for [%s]", name)
		}
		name = fmt.Sprintf("%s_%s", escaped, name)
	}
	table := c.prefix + name
	if !validName.MatchString(table) {
		return "", errors.Errorf("invalid table name [%s]: it must start with a letter or underscore and hold only letters, digits and underscores", table)
	}
	return table, nil
}

// escapeForTableName escapes each param, replacing "-" and "." with identifier-safe
// substitutes, and joins them with "__". A param that contains "_" is rejected: an escaped "_"
// could not be told apart from the separator. A param with any character other than letters,
// digits, "-" and "." is rejected too.
func escapeForTableName(params ...string) (string, error) {
	escaped := make([]string, len(params))
	for i, p := range params {
		if strings.Contains(p, "_") {
			return "", errors.Errorf("scope part [%s] contains '_': only letters, digits, '-' and '.' are allowed", p)
		}
		if !validPart.MatchString(p) {
			return "", errors.Errorf("scope part [%s] contains unsupported characters: only letters, digits, '-' and '.' are allowed", p)
		}
		escaped[i] = escaper.Replace(p)
	}
	return strings.Join(escaped, "__"), nil
}
