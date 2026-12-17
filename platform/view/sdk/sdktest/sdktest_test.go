/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdktest_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/sdktest"
)

func TestDryRunWiring(t *testing.T) {
	t.Parallel()
	require.NoError(t, sdktest.DryRunWiring(t.Context(), nil))
	require.NoError(t, sdktest.DryRunWiring(t.Context(),
		[]driver.Module{&sdk.Module{}},
		sdktest.WithBool("test.bool", true),
		sdktest.WithString("test.string", "foo"),
	))
}
