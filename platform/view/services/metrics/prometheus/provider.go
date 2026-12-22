/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package prometheus

import (
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"

	prom "github.com/prometheus/client_golang/prometheus"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/replacer"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// Provider is a [metrics.Provider] that registers its metrics with the default
// Prometheus registerer. A metric whose Namespace or Subsystem is empty takes it
// from the package path of the code that creates it. Asking again for a metric
// with the same kind and fully qualified name returns the same collector; it
// panics if the options differ from the first request's.
// The zero value is ready to use.
type Provider struct {
	// cache maps "<kind>|<fully-qualified name>" to the collector handed out
	// for that name, so repeated requests bypass the registry. It assumes the
	// default registerer is not swapped while the provider is in use.
	mu    sync.Mutex
	cache sync.Map
}

type cacheEntry struct {
	opts      any
	collector prom.Collector
}

const (
	// callerSkipFrames represents the number of stack frames to skip when determining
	// the calling package name. This skips: (1) getPackageName itself, (2) the method
	// calling getPackageName (e.g., NewCounter/NewGauge/NewHistogram), and (3) the
	// applyNamespaceSubsystem method, to reach the actual caller that initiated the
	// metrics creation.
	callerSkipFrames = 3
)

var replacers = replacer.New(metrics.NamespaceReplacers())

// RegisterReplacer makes the namespace derived from a package path replace s with
// replaceWith wherever s occurs, for names derived after the call. Where registered
// strings overlap at the same position, the longest one is replaced. It panics if s is
// already registered.
func RegisterReplacer(s, replaceWith string) {
	replacers.Register(s, replaceWith)
}

// copyReplacers returns a copy of the registered replacers.
func copyReplacers() map[string]string {
	return replacers.Snapshot()
}

func (*Provider) applyNamespaceSubsystem(namespace, subsystem *string) {
	ns, ss := metrics.Namespace(getPackageName(), copyReplacers())
	if len(*namespace) == 0 {
		*namespace = ns
	}
	if len(*subsystem) == 0 {
		*subsystem = ss
	}
}

// NewCounter returns a counter for o, registered as a Prometheus counter vector.
func (p *Provider) NewCounter(o metrics.CounterOpts) metrics.Counter {
	p.applyNamespaceSubsystem(&o.Namespace, &o.Subsystem)
	// snapshot the retained slices so later caller mutations cannot corrupt
	// the cached definition; LabelHelp is doc-only and never reaches the
	// collector, so it is excluded from the definition
	o.LabelNames = slices.Clone(o.LabelNames)
	o.LabelHelp = nil

	cv := getOrCreate(p, "counter", prom.BuildFQName(o.Namespace, o.Subsystem, o.Name), o, func() *prom.CounterVec {
		return prom.NewCounterVec(prom.CounterOpts{
			Namespace: o.Namespace,
			Subsystem: o.Subsystem,
			Name:      o.Name,
			Help:      o.Help,
		}, o.LabelNames)
	})
	return &counter{cv: cv}
}

// NewGauge returns a gauge for o, registered as a Prometheus gauge vector.
func (p *Provider) NewGauge(o metrics.GaugeOpts) metrics.Gauge {
	p.applyNamespaceSubsystem(&o.Namespace, &o.Subsystem)
	o.LabelNames = slices.Clone(o.LabelNames)
	o.LabelHelp = nil

	gv := getOrCreate(p, "gauge", prom.BuildFQName(o.Namespace, o.Subsystem, o.Name), o, func() *prom.GaugeVec {
		return prom.NewGaugeVec(prom.GaugeOpts{
			Namespace: o.Namespace,
			Subsystem: o.Subsystem,
			Name:      o.Name,
			Help:      o.Help,
		}, o.LabelNames)
	})
	return &gauge{gv: gv}
}

// NewHistogram returns a histogram for o, registered as a Prometheus histogram
// vector.
func (p *Provider) NewHistogram(o metrics.HistogramOpts) metrics.Histogram {
	p.applyNamespaceSubsystem(&o.Namespace, &o.Subsystem)
	o.LabelNames = slices.Clone(o.LabelNames)
	o.LabelHelp = nil
	o.Buckets = slices.Clone(o.Buckets)

	hv := getOrCreate(p, "histogram", prom.BuildFQName(o.Namespace, o.Subsystem, o.Name), o, func() *prom.HistogramVec {
		return prom.NewHistogramVec(prom.HistogramOpts{
			Namespace:                      o.Namespace,
			Subsystem:                      o.Subsystem,
			Name:                           o.Name,
			Help:                           o.Help,
			Buckets:                        o.Buckets,
			NativeHistogramBucketFactor:    o.NativeHistogramBucketFactor,
			NativeHistogramMaxBucketNumber: o.NativeHistogramMaxBucketNumber,
			NativeHistogramZeroThreshold:   o.NativeHistogramZeroThreshold,
		}, o.LabelNames)
	})
	return &histogram{hv: hv}
}

// getPackageName returns the package path of the caller callerSkipFrames stack
// frames above its own, an offset fixed to the metric constructor chain that
// reaches it. It supplies the default namespace and subsystem for metrics that
// leave those fields empty.
//
// A frame whose function name has no path separator, such as "main.main", is
// returned unchanged: there is no package path to strip. It panics if the frame
// cannot be found or resolved to a function, which a caller at a different stack
// depth than the constructor chain can hit.
func getPackageName() string {
	pc, _, _, ok := runtime.Caller(callerSkipFrames)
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

// getOrCreate returns the collector cached under kind and fqName, building and
// registering it on the first request so later requests bypass the registry.
func getOrCreate[V prom.Collector, O any](p *Provider, kind, fqName string, opts O, build func() V) V {
	key := kind + "|" + fqName
	e, ok := p.cache.Load(key)
	if !ok {
		// deferred unlock so that a panicking registration does not leave the
		// lock held
		e = func() any {
			p.mu.Lock()
			defer p.mu.Unlock()
			if e, ok := p.cache.Load(key); ok {
				return e
			}
			entry := &cacheEntry{opts: opts, collector: register(fqName, build())}
			p.cache.Store(key, entry)
			return entry
		}()
	}
	entry, ok := e.(*cacheEntry)
	if !ok {
		panic(errors.Errorf("unexpected cache entry type [%T]", e))
	}
	return fromCache[V](key, entry, opts)
}

// fromCache returns the cached collector after checking that opts match the
// ones it was created with; it panics on mismatch.
func fromCache[V prom.Collector, O any](key string, e *cacheEntry, opts O) V {
	c, sameType := e.collector.(V)
	if sameType && reflect.DeepEqual(e.opts, opts) {
		return c
	}
	panic(errors.Errorf("metric [%s] was requested with a different type or options than it was created with", key))
}

// register registers c and returns it. If an identical collector is already
// registered, that collector is returned instead so all requesters share it.
func register[V prom.Collector](fqName string, c V) prom.Collector {
	err := prom.Register(c)
	if err == nil {
		return c
	}
	are := prom.AlreadyRegisteredError{}
	if errors.As(err, &are) {
		if existing, ok := are.ExistingCollector.(V); ok {
			return existing
		}
		err = errors.Errorf("metric [%s] is already registered with an incompatible collector type %T", fqName, are.ExistingCollector)
	}
	panic(err)
}

type counter struct {
	cv  *prom.CounterVec
	lvs labelValues
}

func (c *counter) With(labelValues ...string) metrics.Counter {
	return &counter{
		cv:  c.cv,
		lvs: c.lvs.With(labelValues...),
	}
}

func (c *counter) Add(delta float64) {
	c.cv.With(makeLabels(c.lvs...)).Add(delta)
}

type gauge struct {
	gv  *prom.GaugeVec
	lvs labelValues
}

func (g *gauge) With(labelValues ...string) metrics.Gauge {
	return &gauge{
		gv:  g.gv,
		lvs: g.lvs.With(labelValues...),
	}
}

func (g *gauge) Set(value float64) {
	g.gv.With(makeLabels(g.lvs...)).Set(value)
}

func (g *gauge) Add(delta float64) {
	g.gv.With(makeLabels(g.lvs...)).Add(delta)
}

type histogram struct {
	hv  *prom.HistogramVec
	lvs labelValues
}

func (h *histogram) With(labelValues ...string) metrics.Histogram {
	return &histogram{
		hv:  h.hv,
		lvs: h.lvs.With(labelValues...),
	}
}

func (h *histogram) Observe(value float64) {
	h.hv.With(makeLabels(h.lvs...)).Observe(value)
}

func makeLabels(labelValues ...string) prom.Labels {
	labels := prom.Labels{}
	for i := 0; i < len(labelValues); i += 2 {
		labels[labelValues[i]] = labelValues[i+1]
	}
	return labels
}

type labelValues []string

func (lvs labelValues) With(pairs ...string) labelValues {
	if len(pairs)%2 != 0 {
		pairs = append(pairs, "unknown")
	}
	next := make(labelValues, len(lvs)+len(pairs))
	copy(next, lvs)
	copy(next[len(lvs):], pairs)
	return next
}
