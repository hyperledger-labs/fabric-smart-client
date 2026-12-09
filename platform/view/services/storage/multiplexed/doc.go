/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package multiplexed is the storage driver that opens each store with the
// driver registered for the type of the persistence the store names, falling
// back to the memory driver when no persistence is configured.
package multiplexed
