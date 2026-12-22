/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package metrics

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/metrics_provider.go -fake-name MetricsProvider . Provider

// A Provider is an abstraction for a metrics provider. It is a factory for
// Counter, Gauge, and Histogram meters.
type Provider interface {
	// NewCounter creates a new instance of a Counter.
	NewCounter(CounterOpts) Counter
	// NewGauge creates a new instance of a Gauge.
	NewGauge(GaugeOpts) Gauge
	// NewHistogram creates a new instance of a Histogram.
	NewHistogram(HistogramOpts) Histogram
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/counter.go -fake-name Counter . Counter

// A Counter represents a monotonically increasing value.
type Counter interface {
	// With returns a Counter with the given labels attached, passed as alternating
	// label names and values. Before the Counter is updated, the With calls together
	// must give a value for each label in LabelNames and for no other label.
	With(labelValues ...string) Counter

	// Add increments a counter value.
	Add(delta float64)
}

// CounterOpts is used to provide basic information about a counter to the
// metrics subsystem.
type CounterOpts struct {
	// Namespace, Subsystem, and Name are components of the fully-qualified name
	// of the Metric. The fully-qualified name is created by joining these
	// components with an appropriate separator. Only Name is mandatory, the
	// others merely help structuring the name.
	Namespace string
	// Subsystem is the middle component. The Prometheus provider replaces an empty Namespace
	// or Subsystem with the one that the [Namespace] function derives for the package
	// creating the metric.
	Subsystem string
	// Name is the last component, and the only mandatory one.
	Name string

	// Help provides information about this metric.
	Help string

	// LabelNames provides the names of the labels that can be attached to this
	// metric. When a metric is recorded, label values must be provided for each
	// of these label names.
	LabelNames []string

	// LabelHelp describes the labels, keyed by label name. The Prometheus
	// provider ignores it.
	LabelHelp map[string]string
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/gauge.go -fake-name Gauge . Gauge

// A Gauge is a meter that expresses the current value of some metric.
type Gauge interface {
	// With returns a Gauge with the given labels attached, passed as alternating
	// label names and values. Before the Gauge is updated, the With calls together
	// must give a value for each label in LabelNames and for no other label.
	With(labelValues ...string) Gauge

	// Add increments a Gauge value.
	Add(delta float64) // TODO: consider removing

	// Set is used to update the current value associated with a Gauge.
	Set(value float64)
}

// GaugeOpts is used to provide basic information about a gauge to the
// metrics subsystem.
type GaugeOpts struct {
	// Namespace, Subsystem, and Name are components of the fully-qualified name
	// of the Metric. The fully-qualified name is created by joining these
	// components with an appropriate separator. Only Name is mandatory, the
	// others merely help structuring the name.
	Namespace string
	// Subsystem is the middle component. The Prometheus provider replaces an empty Namespace
	// or Subsystem with the one that the [Namespace] function derives for the package
	// creating the metric.
	Subsystem string
	// Name is the last component, and the only mandatory one.
	Name string

	// Help provides information about this metric.
	Help string

	// LabelNames provides the names of the labels that can be attached to this
	// metric. When a metric is recorded, label values must be provided for each
	// of these label names.
	LabelNames []string

	// LabelHelp describes the labels, keyed by label name. The Prometheus
	// provider ignores it.
	LabelHelp map[string]string
}

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/histogram.go -fake-name Histogram . Histogram

// A Histogram is a meter that records an observed value into quantized
// buckets.
type Histogram interface {
	// With returns a Histogram with the given labels attached, passed as alternating
	// label names and values. Before the Histogram is updated, the With calls together
	// must give a value for each label in LabelNames and for no other label.
	With(labelValues ...string) Histogram
	// Observe records value in the histogram.
	Observe(value float64)
}

// HistogramOpts is used to provide basic information about a histogram to the
// metrics subsystem.
type HistogramOpts struct {
	// Namespace, Subsystem, and Name are components of the fully-qualified name
	// of the Metric. The fully-qualified name is created by joining these
	// components with an appropriate separator. Only Name is mandatory, the
	// others merely help structuring the name.
	Namespace string
	// Subsystem is the middle component. The Prometheus provider replaces an empty Namespace
	// or Subsystem with the one that the [Namespace] function derives for the package
	// creating the metric.
	Subsystem string
	// Name is the last component, and the only mandatory one.
	Name string

	// Help provides information about this metric.
	Help string

	// Buckets can be used to provide the bucket boundaries for Prometheus. When
	// omitted, the default Prometheus bucket values are used.
	Buckets []float64

	// NativeHistogramBucketFactor determines the resolution of native histogram
	// buckets. A value of 1.1 (schema=3) means each bucket boundary is ~9% wider
	// than the previous. Setting this to a value > 1 enables native histogram
	// collection alongside classic buckets (dual mode). When zero, only classic
	// buckets are used.
	NativeHistogramBucketFactor float64

	// NativeHistogramMaxBucketNumber is the maximum number of populated sparse
	// buckets allowed. If this limit is exceeded during observation, the
	// histogram resolution is reduced (buckets are merged) to stay within the
	// limit. A value of 0 means no limit.
	NativeHistogramMaxBucketNumber uint32

	// NativeHistogramZeroThreshold defines the width of the zero bucket.
	// Observations in the range [-ZeroThreshold, +ZeroThreshold] are counted in
	// a dedicated zero bucket. A value of 0 means the Prometheus default
	// threshold; a negative value means the zero bucket only contains
	// observations that are exactly zero. It applies only when native
	// histograms are enabled.
	NativeHistogramZeroThreshold float64

	// LabelNames provides the names of the labels that can be attached to this
	// metric. When a metric is recorded, label values must be provided for each
	// of these label names.
	LabelNames []string

	// LabelHelp describes the labels, keyed by label name. The Prometheus
	// provider ignores it.
	LabelHelp map[string]string
}
