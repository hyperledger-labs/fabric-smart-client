/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package disabled

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// Provider is a [metrics.Provider] whose metrics record nothing.
type Provider struct{}

// NewCounter returns a [Counter].
func (*Provider) NewCounter(_ metrics.CounterOpts) metrics.Counter { return &Counter{} }

// NewGauge returns a [Gauge].
func (*Provider) NewGauge(_ metrics.GaugeOpts) metrics.Gauge { return &Gauge{} }

// NewHistogram returns a [Histogram].
func (*Provider) NewHistogram(_ metrics.HistogramOpts) metrics.Histogram { return &Histogram{} }

// Counter is a [metrics.Counter] that records nothing.
type Counter struct{}

// Add does nothing.
func (*Counter) Add(_ float64) {}

// With returns c.
func (c *Counter) With(_ ...string) metrics.Counter {
	return c
}

// Gauge is a [metrics.Gauge] that records nothing.
type Gauge struct{}

// Add does nothing.
func (*Gauge) Add(_ float64) {}

// Set does nothing.
func (*Gauge) Set(_ float64) {}

// With returns g.
func (g *Gauge) With(_ ...string) metrics.Gauge {
	return g
}

// Histogram is a [metrics.Histogram] that records nothing.
type Histogram struct{}

// Observe does nothing.
func (*Histogram) Observe(_ float64) {}

// With returns h.
func (h *Histogram) With(_ ...string) metrics.Histogram {
	return h
}
