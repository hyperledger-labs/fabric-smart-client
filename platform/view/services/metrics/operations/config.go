/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package operations

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/metrics/opsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var logger = logging.MustGetLogger()

// NewOptionsFromConfig returns the options of the operations system read from fsc.metrics,
// and logs the warning of a client-certificate requirement no listener can meet, if any.
//
// fsc.metrics.clientAuthRequired is deliberately separate from any listener's TLS: it demands
// a verified client certificate on /metrics and /logspec specifically, which is stricter than
// the listener may be. NWO relies on exactly that — its web listener verifies a client
// certificate only if one is offered, while scraping metrics requires one. The key defaults
// to true, because /logspec changes the process-wide log spec; only an explicit false
// serves the endpoints without a certificate.
func NewOptionsFromConfig(c driver.ConfigService) (*Options, error) {
	requireClientCert, warning, err := opsconfig.ClientAuth(c)
	if err != nil {
		return nil, err
	}
	if warning != "" {
		logger.Warn(warning)
	}
	return &Options{
		Metrics:           MetricsOptions{Provider: c.GetString("fsc.metrics.provider")},
		Version:           "1.0.0",
		Logger:            logging.MustGetLogger().With("server", "MetricsServer"),
		RequireClientCert: requireClientCert,
	}, nil
}
