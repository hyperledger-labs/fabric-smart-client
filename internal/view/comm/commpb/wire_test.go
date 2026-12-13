/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commpb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/comm/commpb"
)

// TestWireNames pins the full name of the view packet: the .proto file keeps `package comm;`
// wherever it lives.
func TestWireNames(t *testing.T) {
	t.Parallel()
	assert.EqualValues(t, "comm.ViewPacket", (&commpb.ViewPacket{}).ProtoReflect().Descriptor().FullName())
}
