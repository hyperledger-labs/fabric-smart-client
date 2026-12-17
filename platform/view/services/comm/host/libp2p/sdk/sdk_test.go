/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/sdktest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p/sdk"
)

// The module's host provider installs on top of the view SDK.
func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), []driver.Module{&viewsdk.Module{}, sdk.Module{}}, sdktest.WithString("fsc.p2p.type", "libp2p")))
}
