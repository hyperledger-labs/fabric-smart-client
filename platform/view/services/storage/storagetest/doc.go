/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package storagetest tests storage drivers. [Run] checks that a
// [driver.Driver] opens every store and that its key-value store behaves as
// the other drivers' do; [Persistences] and [MockTypeConfig] build the
// persistence configurations such tests pass to a driver.
package storagetest
