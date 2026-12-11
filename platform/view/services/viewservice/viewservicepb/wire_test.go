/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservicepb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// TestWireNames pins the names that clients and nodes of other releases see on the wire: the
// .proto file keeps `package protos;` wherever it lives.
func TestWireNames(t *testing.T) {
	t.Parallel()
	assert.EqualValues(t, "protos.Command", (&viewservicepb.Command{}).ProtoReflect().Descriptor().FullName())
	assert.Equal(t, "/protos.ViewService/ProcessCommand", viewservicepb.ViewService_ProcessCommand_FullMethodName)
}
