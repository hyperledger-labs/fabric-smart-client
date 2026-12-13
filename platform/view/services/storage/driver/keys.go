/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// The key and value types that state is stored and versioned under.
type (
	// PKey is the key a state is stored under within its namespace.
	PKey = string
	// RawValue is the serialized value of a state.
	RawValue = []byte
	// Metadata is the metadata of a state, by name.
	Metadata = map[string][]byte
)
