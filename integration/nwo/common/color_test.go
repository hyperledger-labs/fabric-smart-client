/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package common_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
)

// TestColorSkipsRed checks that the process names get green to white, then their bright
// variants, and never red, the color of an error.
func TestColorSkipsRed(t *testing.T) {
	t.Parallel()
	var got []string
	for i := range uint(13) {
		got = append(got, common.Color(i))
	}
	require.Equal(t, []string{
		"32m", "33m", "34m", "35m", "36m", "37m",
		"92m", "93m", "94m", "95m", "96m", "97m",
		"32m",
	}, got)
}
