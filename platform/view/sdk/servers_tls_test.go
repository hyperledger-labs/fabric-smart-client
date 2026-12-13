/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/config/configtest"
)

// A removed key must be named alongside its replacement.
func TestCheckTLSConfigRejectsRemovedKey(t *testing.T) {
	t.Parallel()
	// A removed key that lives OUTSIDE any tls: block, so only the explicit check can catch
	// it. The renamed keys *inside* a tls: block are rejected by the strict subtree decode
	// instead, and need no table entry — see internal/view/tlsconfig/removed.go.
	cs := configtest.ServiceFrom(t, `
fsc:
  metrics:
    prometheus:
      tls: true
`)

	err := CheckTLSConfig(cs)
	require.ErrorContains(t, err, "has been removed")
	require.ErrorContains(t, err, "fsc.metrics.clientAuthRequired")
}
