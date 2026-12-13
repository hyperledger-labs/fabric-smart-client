/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sqlstore holds what the SQL storage drivers and the SQL stores built
// on them share: the connection pools of a persistence ([RWDB], [Pools]), table
// naming, query timeouts, schema creation and row iterators, the placeholder
// styles, and SimpleKeyDataStore, a table of values written once per key. The
// dialect drivers and their helpers (error mapping, isolation levels, primary-key
// reordering) are in the postgres and sqlite subpackages, schema versioning in
// migrate.
package sqlstore
