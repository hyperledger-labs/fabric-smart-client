/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package tracing builds the node's OpenTelemetry tracer provider from its configuration and
// records, per tracer, an operations counter and a duration histogram.
package tracing

import (
	"fmt"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// Provider is an alias for the OpenTelemetry trace.TracerProvider.
type Provider = trace.TracerProvider

type metricsProvider interface {
	NewCounter(opts metrics.CounterOpts) metrics.Counter
	NewHistogram(opts metrics.HistogramOpts) metrics.Histogram
}

// NewProviderWithBackingProvider returns a Provider whose tracers delegate spans to tp
// and record, per tracer, an operations counter and a duration histogram in mp.
func NewProviderWithBackingProvider(tp Provider, mp metricsProvider) Provider {
	return &tracerProvider{metricsProvider: mp, backingProvider: tp}
}

type tracerProvider struct {
	embedded.TracerProvider

	metricsProvider metricsProvider
	backingProvider Provider
}

func (p *tracerProvider) Tracer(name string, options ...trace.TracerOption) trace.Tracer {
	if len(name) == 0 {
		panic("tracer name cannot be empty")
	}
	c := trace.NewTracerConfig(options...)

	opts := extractMetricsOpts(c.InstrumentationAttributes())
	return &tracer{
		backingTracer: p.backingProvider.Tracer(name, options...),
		namespace:     opts.Namespace,
		labelNames:    opts.LabelNames,
		operations: p.metricsProvider.NewCounter(metrics.CounterOpts{
			Namespace:  opts.Namespace,
			Subsystem:  opts.Subsystem,
			Name:       fmt.Sprintf("%s_operations", name),
			Help:       fmt.Sprintf("Counter of '%s' operations", name),
			LabelNames: opts.LabelNames,
		}),
		duration: p.metricsProvider.NewHistogram(metrics.HistogramOpts{
			Namespace:  opts.Namespace,
			Subsystem:  opts.Subsystem,
			Name:       fmt.Sprintf("%s_duration", name),
			Help:       fmt.Sprintf("Histogram for the duration of '%s' operations", name),
			LabelNames: opts.LabelNames,
		}),
	}
}

// GetProvider returns the Provider from the passed view.ServiceProvider.
// It returns an error if Provider does not exist.
func GetProvider(sp view.ServiceProvider) (Provider, error) {
	return lookup.Get[Provider](sp)
}
