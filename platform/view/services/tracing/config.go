/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tracing

import (
	"fmt"
	"runtime"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/replacer"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

const (
	namespaceKey  = "namespace"
	subsystemKey  = "subsystem"
	labelNamesKey = "label_names"
)

// LabelName is the name of a metric label.
type LabelName = string

// MetricsOpts names the metrics a tracer records for its spans: Namespace and
// Subsystem prefix the metric names, and LabelNames are the labels the metrics
// carry.
type MetricsOpts struct {
	// Namespace is the namespace of the metric names. WithMetricsOpts replaces an empty one
	// with the one [metrics.Namespace] derives from the caller's package.
	Namespace string
	// Subsystem is the subsystem of the metric names. WithMetricsOpts replaces an empty one
	// with the one [metrics.Namespace] derives from the caller's package.
	Subsystem string
	// LabelNames are the labels of the metrics. A span sets each label to the value of its
	// attribute with the same key, or to empty if the span has no such attribute.
	LabelNames []LabelName
}

var replacers = replacer.New(metrics.NamespaceReplacers())

// RegisterReplacer makes the namespace derived from a package path replace s with
// replaceWith wherever s occurs, for names derived after the call. Where registered
// strings overlap at the same position, the longest one is replaced. It panics if s is
// already registered.
func RegisterReplacer(s, replaceWith string) {
	replacers.Register(s, replaceWith)
}

// replacersSnapshot returns a snapshot of the registered replacer map. The returned
// map is a copy: callers can read or mutate it freely without affecting the
// internal state or racing with concurrent RegisterReplacer calls.
func replacersSnapshot() map[string]string {
	return replacers.Snapshot()
}

// WithMetricsOpts returns a tracer option that sets the metrics of the tracer to
// o. An empty Namespace or Subsystem is taken from the package path of the
// caller.
func WithMetricsOpts(o MetricsOpts) trace.TracerOption {
	namespace, subsystem := metrics.Namespace(getPackageName(), replacersSnapshot())
	if len(o.Namespace) == 0 {
		o.Namespace = namespace
	}
	if len(o.Subsystem) == 0 {
		o.Subsystem = subsystem
	}
	set := attribute.NewSet(
		attribute.String(namespaceKey, o.Namespace),
		attribute.String(subsystemKey, o.Subsystem),
		attribute.StringSlice(labelNamesKey, o.LabelNames),
	)
	return trace.WithInstrumentationAttributes(set.ToSlice()...)
}

func extractMetricsOpts(attrs attribute.Set) MetricsOpts {
	o := MetricsOpts{}
	if val, ok := attrs.Value(namespaceKey); ok {
		o.Namespace = val.AsString()
	}
	if val, ok := attrs.Value(subsystemKey); ok {
		o.Subsystem = val.AsString()
	}
	if val, ok := attrs.Value(labelNamesKey); ok {
		o.LabelNames = val.AsStringSlice()
	}
	return o
}

func getPackageName() string {
	pc, _, _, ok := runtime.Caller(2)
	if !ok {
		panic("getPackageName: unable to retrieve caller information using runtime.Caller")
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		panic(fmt.Sprintf("getPackageName: unable to retrieve function for PC: %v", pc))
	}
	fullFuncName := fn.Name()
	lastSlash := strings.LastIndex(fullFuncName, "/")
	if lastSlash == -1 {
		return fullFuncName
	}
	dotAfterSlash := strings.Index(fullFuncName[lastSlash:], ".")
	return fullFuncName[:lastSlash+dotAfterSlash]
}
