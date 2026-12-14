/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sqlstore holds the SQL stores written once for every dialect: the
// key-value store the dialect drivers build, parameterised by its placeholder
// style, and SimpleKeyDataStore, a table of values written once per key. It
// also holds what the dialect drivers share: their connection pools (Pools),
// IsolationLevelMapper, and the node-wide migrate options (MigrateOptions).
package sqlstore
