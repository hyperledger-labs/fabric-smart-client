/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/config/configtest"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/tlsconfig"
)

// fsc.metrics.tls is independent of fsc.web.tls. Without an address of its own the operations
// endpoints share the web listener and whatever TLS it has, which cannot express a plaintext
// metrics endpoint behind a TLS web listener; fsc.metrics.address gives them a listener whose
// TLS is resolved on its own.
func TestMetricsTLSIsIndependentOfWeb(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  tls:
    enabled: true
    cert:
      file: server.crt
    key:
      file: server.key
  web:
    enabled: true
    address: 127.0.0.1:0
  metrics:
    address: 127.0.0.1:0
    provider: prometheus
    tls:
      enabled: false
`)

	ops, err := newOperationsServer(p, nil)
	require.NoError(t, err)
	require.NotNil(t, ops.Own, "an address of its own means a listener of its own")

	metricsTLS, err := tlsconfig.ResolveServer(p, "fsc.tls", "fsc.metrics.tls")
	require.NoError(t, err)
	require.False(t, metricsTLS.UseTLS, "explicit false must beat the inherited true")

	web, err := tlsconfig.ResolveServer(p, "fsc.tls", "fsc.web.tls")
	require.NoError(t, err)
	require.True(t, web.UseTLS, "and must not disturb the sibling listener")
}

// Without an address the operations endpoints stay on the web listener, as today. Silently
// dropping /logspec and /metrics would be a regression, so this stays supported.
func TestOperationsSharesWebListenerWhenNoAddress(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  web:
    enabled: true
    address: 127.0.0.1:0
  metrics:
    provider: prometheus
`)

	ops, err := newOperationsServer(p, nil)
	require.NoError(t, err)
	require.Nil(t, ops.Own, "no address means no listener of its own")
}

// A metrics TLS block that cannot be honoured is an error, not a warning: the configuration
// would otherwise claim transport security the shared listener does not provide.
func TestMetricsTLSWithoutAddressIsAnError(t *testing.T) {
	t.Parallel()
	p := configtest.ProviderFrom(t, `
fsc:
  web:
    enabled: true
    address: 127.0.0.1:0
  metrics:
    provider: prometheus
    tls:
      enabled: true
`)

	_, err := newOperationsServer(p, nil)
	require.ErrorContains(t, err, "fsc.metrics.address")
}
