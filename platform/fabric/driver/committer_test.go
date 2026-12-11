/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver_test

import (
	"testing"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestValidationCodeString(t *testing.T) {
	t.Parallel()

	require.Equal(t, "valid", driver.Valid.String())
	require.Equal(t, "invalid", driver.Invalid.String())
	require.Equal(t, "busy", driver.Busy.String())
	require.Equal(t, "unknown", driver.Unknown.String())
	require.Equal(t, "unknown(99)", driver.ValidationCode(99).String())
}

func TestMapValidationCode(t *testing.T) {
	t.Parallel()

	code, name := driver.MapValidationCode(int32(pb.TxValidationCode_VALID))
	require.Equal(t, driver.Valid, code)
	require.Equal(t, "VALID", name)

	code, name = driver.MapValidationCode(int32(pb.TxValidationCode_INVALID_OTHER_REASON))
	require.Equal(t, driver.Invalid, code)
	require.Equal(t, "INVALID_OTHER_REASON", name)

	code, _ = driver.MapValidationCode(int32(pb.TxValidationCode_INVALID_ENDORSER_TRANSACTION))
	require.Equal(t, driver.Invalid, code)
}
