/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/sdktest"
	libp2phost "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/host/libp2p"
)

// TestCommTypeMatchesHost ties fsc.LibP2P, which nwo writes to fsc.p2p.type, to the type of
// the libp2p host provider.
func TestCommTypeMatchesHost(t *testing.T) {
	t.Parallel()
	require.Equal(t, libp2phost.P2PCommunicationType, fsc.LibP2P)
}

// The module's host provider installs on top of the view SDK.
func TestWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), []driver.Module{&viewsdk.Module{}, libp2p.Module{}}, sdktest.WithString("fsc.p2p.type", "libp2p")))
}
