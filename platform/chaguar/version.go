/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaguar

import "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/vault"

// MarshalVersion encodes the version of a Chaguar key, as the committer's query service
// returns it and a read-write set records it: a protobuf varint.
func MarshalVersion(v uint64) []byte {
	return vault.MarshalVersion(v)
}

// UnmarshalVersion decodes a version [MarshalVersion] encoded. It returns 0 for an empty or
// truncated encoding.
func UnmarshalVersion(raw []byte) uint64 {
	return vault.UnmarshalVersion(raw)
}
