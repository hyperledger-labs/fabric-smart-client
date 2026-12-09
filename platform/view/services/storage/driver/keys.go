/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// The key and value types that state is stored and versioned under.
type (
	PKey       = string
	RawValue   = []byte
	Metadata   = map[string][]byte
	RawVersion = []byte
)
