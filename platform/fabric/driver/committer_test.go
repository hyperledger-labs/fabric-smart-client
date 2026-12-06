/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver_test

import (
	"testing"

	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestStatusName(t *testing.T) {
	t.Parallel()

	require.Equal(t, "valid", driver.StatusName(driver.Valid))
	require.Equal(t, "invalid", driver.StatusName(driver.Invalid))
	require.Equal(t, "busy", driver.StatusName(driver.Busy))
	require.Equal(t, "unknown", driver.StatusName(driver.Unknown))
	require.Equal(t, "unknown(99)", driver.StatusName(driver.ValidationCode(99)))
}

func TestMapValidationCode(t *testing.T) {
	t.Parallel()

	code, name := driver.MapValidationCode(int32(peer.TxValidationCode_VALID))
	require.Equal(t, driver.Valid, code)
	require.Equal(t, "VALID", name)

	code, name = driver.MapValidationCode(int32(peer.TxValidationCode_INVALID_OTHER_REASON))
	require.Equal(t, driver.Invalid, code)
	require.Equal(t, "INVALID_OTHER_REASON", name)

	code, _ = driver.MapValidationCode(int32(peer.TxValidationCode_INVALID_ENDORSER_TRANSACTION))
	require.Equal(t, driver.Invalid, code)
}
