/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package kvs is a typed key-value store over a storage driver KeyValueStore: it
// stores values as JSON in one namespace, caches them, and builds and splits
// composite keys. [NewFromConfig] opens the node's default store, the one
// fsc.kvs.persistence names.
package kvs
