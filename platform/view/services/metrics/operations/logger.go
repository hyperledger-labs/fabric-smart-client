/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package operations

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

// NewLogger returns l, or the package's default logger if l is nil.
func NewLogger(l Logger) Logger {
	if l == nil {
		return logging.MustGetLogger()
	}
	return l
}
