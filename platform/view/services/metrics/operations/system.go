/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package operations

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	web "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/web/server"
)

// Logger is the subset of logging this package needs.
//
// Implemented by FSC only; methods may be added in minor releases.
type Logger interface {
	// Debugf logs a formatted message at debug level.
	Debugf(template string, args ...any)
	// Info logs a message at info level.
	Info(...any)
	// Warn logs a message at warning level.
	Warn(args ...any)
	// Warnf logs a formatted message at warning level.
	Warnf(template string, args ...any)
}

// MetricsOptions selects the metrics backend.
type MetricsOptions struct {
	// Provider names the metrics backend: "prometheus" serves the metrics at /metrics. Empty
	// serves no /metrics endpoint; any other value serves none either and logs a warning.
	Provider string
}

// Options configures the operations system.
type Options struct {
	// Metrics selects the metrics backend.
	Metrics MetricsOptions
	// Version is the value Start gives the version label of the FSC version gauge.
	// NewOptionsFromConfig sets it to the FSC module version that `node version` reports.
	Version string
	// Logger is the logger the view SDK passes, through [NewLogger], to NewOperationSystem;
	// nil means the default logger. NewOperationSystem does not read this field.
	Logger Logger
	// ClientAuth says whether the operations endpoints (/metrics, /logspec) demand a verified
	// client certificate, even when the listener itself only verifies one if offered. The zero
	// value demands one, and a request without it is rejected with 401; web.NoClientAuth serves
	// every request. An endpoint cannot require a certificate the listener never asks for, so
	// the listener must request client certificates (TLS with client root CAs); otherwise every
	// request is rejected.
	ClientAuth web.ClientAuth
}

// Server is the listener the operations endpoints are registered on.
//
// Implemented by FSC only; methods may be added in minor releases.
type Server interface {
	// RegisterHandler mounts handler at pattern s with client authentication auth.
	RegisterHandler(s string, handler http.Handler, auth web.ClientAuth)
}

// System serves the node's operations endpoints and owns its metrics provider.
type System struct {
	metrics.Provider

	// Server is the listener the operations endpoints are registered on.
	Server          Server
	logger          Logger
	options         Options
	collectorTicker *time.Ticker
	sendTicker      *time.Ticker
	versionGauge    metrics.Gauge
}

// NewOperationSystem registers the operations endpoints on server and sets up the
// metrics provider. With an unknown provider name it logs a warning and serves no
// /metrics endpoint.
func NewOperationSystem(server Server, l Logger, metricsProvider metrics.Provider, o *Options) (*System, error) {
	system := &System{
		Server:  server,
		logger:  l,
		options: *o,
	}
	system.initializeLoggingHandler(o.ClientAuth)
	if err := system.initializeMetricsProvider(metricsProvider, o.Metrics); err != nil {
		return nil, errors.Wrap(err, "failed to initialize metrics provider")
	}

	return system, nil
}

// Start publishes the version gauge. The endpoints are already registered by this point.
func (s *System) Start() error {
	s.versionGauge.With("version", s.options.Version).Set(1)
	return nil
}

// Stop halts the collector tickers. It is safe to call when Start was never called.
func (s *System) Stop() error {
	if s.collectorTicker != nil {
		s.collectorTicker.Stop()
		s.collectorTicker = nil
	}
	if s.sendTicker != nil {
		s.sendTicker.Stop()
		s.sendTicker = nil
	}
	return nil
}

func (s *System) initializeMetricsProvider(provider metrics.Provider, m MetricsOptions) error {
	s.logger.Debugf("Initializing metrics provider: [%s]", m.Provider)
	s.Provider = provider
	switch m.Provider {
	case "prometheus":
		// swagger:operation GET /metrics operations metrics
		// ---
		// responses:
		//     '200':
		//        description: Ok.
		s.Server.RegisterHandler("/metrics", promhttp.Handler(), s.options.ClientAuth)
	case "":
		s.logger.Info("metrics disabled")
	default:
		s.logger.Warnf("unknown provider type: %s; metrics disabled", m.Provider)
	}
	s.versionGauge = versionGauge(s.Provider)
	return nil
}

func (s *System) initializeLoggingHandler(auth web.ClientAuth) {
	// swagger:operation GET /logspec operations logspecget
	// ---
	// summary: Retrieves the active logging spec for a node.
	// responses:
	//     '200':
	//        description: Ok.

	// swagger:operation PUT /logspec operations logspecput
	// ---
	// summary: Updates the active logging spec for a node.
	//
	// parameters:
	// - name: payload
	//   in: formData
	//   type: string
	//   description: The payload must consist of a single attribute named spec.
	//   required: true
	// responses:
	//     '204':
	//        description: No content.
	//     '400':
	//        description: Bad request.
	// consumes:
	//   - multipart/form-data
	s.Server.RegisterHandler("/logspec", logging.NewSpecHandler(), auth)
}
