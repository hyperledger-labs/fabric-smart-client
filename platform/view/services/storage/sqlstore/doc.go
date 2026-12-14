/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sqlstore holds what the SQL storage drivers and the SQL stores built
// on them share: the connection pools of a persistence ([RWDB], [DBProvider]),
// table naming, query timeouts, schema creation and row iterators. The dialect
// drivers are in the postgres and sqlite subpackages, schema versioning in
// migrate.
package sqlstore
