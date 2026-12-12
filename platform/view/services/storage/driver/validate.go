/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"regexp"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var nsRegexp = regexp.MustCompile("^[a-zA-Z0-9._-]{1,128}$")

// ValidateNs returns an error unless ns is 1 to 128 characters from [a-zA-Z0-9._-].
func ValidateNs(ns string) error {
	if !nsRegexp.MatchString(ns) {
		return errors.Errorf("namespace '%s' is invalid", ns)
	}

	return nil
}
