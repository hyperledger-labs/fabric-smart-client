/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package kvs

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// CreateCompositeKey builds a composite key from objectType and attributes, using the
// encoding of the Fabric chaincode shim. See driver.CreateCompositeKey.
func CreateCompositeKey(objectType string, attributes []string) (string, error) {
	return driver.CreateCompositeKey(objectType, attributes)
}

// MustCreateCompositeKey is like CreateCompositeKey but panics if objectType or an
// attribute is invalid.
func MustCreateCompositeKey(objectType string, attributes []string) string {
	k, err := driver.CreateCompositeKey(objectType, attributes)
	if err != nil {
		panic(err)
	}
	return k
}

// SplitCompositeKey splits a composite key built by CreateCompositeKey into its
// objectType and attributes. It returns an error if compositeKey does not start with
// the composite key prefix or contains no separator. Like the Fabric chaincode shim,
// it ignores any text after the last separator.
func SplitCompositeKey(compositeKey string) (string, []string, error) {
	return driver.SplitCompositeKey(compositeKey)
}
