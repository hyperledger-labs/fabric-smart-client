/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

// Test helpers for the external rwset_test package.
var (
	BuildTestEnvelope    = buildTestEnvelope
	MustMarshalProto     = mustMarshalProto
	BuildValidRWSetBytes = buildValidRWSetBytes
)

// SetHandler replaces the payload handler of l.
func (l *Loader) SetHandler(h RWSetPayloadHandler) { l.handler = h }
