/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// The key and value types that state is stored and versioned under.
type (
	PKey       = string
	MKey       = string
	RawValue   = []byte
	Metadata   = map[MKey][]byte
	RawVersion = []byte
)
