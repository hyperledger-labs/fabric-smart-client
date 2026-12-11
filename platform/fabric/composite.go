/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// CreateRangeKeysForPartialCompositeKey returns the start and end keys of a range scan
// over all composite keys that begin with objectType and attributes.
func CreateRangeKeysForPartialCompositeKey(objectType string, attributes []string) (startKey, endKey string, err error) {
	return driver.CreateRangeKeysForPartialCompositeKey(objectType, attributes...)
}

// SplitCompositeKey splits a composite key into its objectType and attributes.
// A key that is not a composite key is returned unchanged as the objectType, with no
// attributes and no error, so callers can derive keys from plain and composite keys alike.
func SplitCompositeKey(compositeKey string) (string, []string, error) {
	if !driver.IsCompositeKey(compositeKey) || strings.IndexByte(compositeKey[1:], 0) < 0 {
		return compositeKey, nil, nil
	}
	objectType, attrs, err := driver.SplitCompositeKey(compositeKey)
	if err != nil {
		return "", nil, err
	}
	if len(attrs) == 0 {
		attrs = nil
	}
	return objectType, attrs, nil
}
