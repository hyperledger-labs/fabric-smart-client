/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package preamblepb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble/preamblepb"
)

// TestWireNames pins the full name of the preamble message: the .proto file keeps
// `package preamble;` wherever it lives.
func TestWireNames(t *testing.T) {
	t.Parallel()
	assert.EqualValues(t, "preamble.Preamble", (&preamblepb.Preamble{}).ProtoReflect().Descriptor().FullName())
}
