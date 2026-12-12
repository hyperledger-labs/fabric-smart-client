/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package security

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// fakeProvider records the counter options and the per-label-set counts.
type fakeProvider struct {
	metrics.Provider
	opts   metrics.CounterOpts
	mu     sync.Mutex
	counts map[string]float64
}

// kindOther stands for a second check, so the tests can show kinds are rate-limited apart.
const kindOther Kind = "other"

func (p *fakeProvider) NewCounter(o metrics.CounterOpts) metrics.Counter {
	p.opts = o
	p.counts = map[string]float64{}
	return &fakeCounter{p: p}
}

type fakeCounter struct {
	p      *fakeProvider
	labels []string
}

func (c *fakeCounter) With(labelValues ...string) metrics.Counter {
	return &fakeCounter{p: c.p, labels: append(append([]string{}, c.labels...), labelValues...)}
}

func (c *fakeCounter) Add(delta float64) {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	key := ""
	for _, l := range c.labels {
		key += l + "|"
	}
	c.p.counts[key] += delta
}

func TestRejections_CountsByKind(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{}
	r := NewRejections(p)

	r.Report(t.Context(), Rejection{Kind: KindUnauthorized, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})
	r.Report(t.Context(), Rejection{Kind: KindUnauthorized, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})

	require.Equal(t, "rejections", p.opts.Name)
	require.Empty(t, p.opts.Namespace)
	require.Equal(t, []string{"kind"}, p.opts.LabelNames)
	require.Equal(t, map[string]float64{"kind|unauthorized|": 2}, p.counts)
}

func TestRejections_RateLimitsWarnLogs(t *testing.T) {
	t.Parallel()
	r := NewRejections(nil)
	now := time.Unix(1000, 0)
	r.now = func() time.Time { return now }
	warns := map[Kind]int{}
	var lastLine string
	r.warnf = func(_ context.Context, template string, args ...any) {
		warns[args[0].(Kind)]++
		lastLine = fmt.Sprintf(template, args...)
	}

	for range 100 {
		r.Report(t.Context(), Rejection{Kind: KindUnauthorized, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})
		r.Report(t.Context(), Rejection{Kind: kindOther, Peer: []byte("peer"), Ref: "tx1\nforged", Reason: "bad"})
		now = now.Add(time.Millisecond)
	}
	require.Equal(t, map[Kind]int{KindUnauthorized: 1, kindOther: 1}, warns)
	require.Equal(t, "security rejection [other] from peer ["+view.Identity("peer").String()+`] for "tx1\nforged": bad`, lastLine)

	now = now.Add(time.Second)
	r.Report(t.Context(), Rejection{Kind: KindUnauthorized, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})
	require.Equal(t, 2, warns[KindUnauthorized])
}

// TestRejections_EmptyFields checks the warn line of a rejection that leaves Ref
// and Peer out.
func TestRejections_EmptyFields(t *testing.T) {
	t.Parallel()
	r := NewRejections(nil)
	var line string
	r.warnf = func(_ context.Context, template string, args ...any) { line = fmt.Sprintf(template, args...) }

	r.Report(t.Context(), Rejection{Kind: KindBindingRefused, Reason: "refused"})

	require.Equal(t, `security rejection [binding_refused] from peer [`+view.Identity(nil).String()+`] for "": refused`, line)
}

// The fallback is shared, so its rate limit holds across GetRejections calls.
// This is the only test that touches it.
func TestGetRejections_NoneRegisteredIsSharedNoop(t *testing.T) {
	t.Parallel()
	r := GetRejections(newProvider())
	require.NotNil(t, r)
	require.Same(t, r, GetRejections(newProvider()))

	// The fallback outlives the test, so clear its rate limit: a previous run
	// (-count=N) leaves kindOther logged, which would suppress the first line.
	r.mu.Lock()
	r.logged = map[Kind]time.Time{}
	r.mu.Unlock()
	warns := 0
	warnf := r.warnf
	t.Cleanup(func() { r.warnf = warnf })
	r.warnf = func(context.Context, string, ...any) { warns++ }
	GetRejections(newProvider()).Report(t.Context(), Rejection{Kind: kindOther, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})
	GetRejections(newProvider()).Report(t.Context(), Rejection{Kind: kindOther, Peer: []byte("peer"), Ref: "tx1", Reason: "bad"})
	require.Equal(t, 1, warns)
}

func TestGetRejections_ReturnsRegistered(t *testing.T) {
	t.Parallel()
	sp := newProvider()
	r := NewRejections(nil)
	sp.services[reflect.TypeOf(r)] = r
	require.Same(t, r, GetRejections(sp))
}

// provider is a view.ServiceProvider over a map; viewservice imports this package
// through the endpoint service, so its provider cannot be used here.
type provider struct{ services map[reflect.Type]any }

func newProvider() *provider { return &provider{services: map[reflect.Type]any{}} }

func (p *provider) GetService(v any) (any, error) {
	if s, ok := p.services[v.(reflect.Type)]; ok {
		return s, nil
	}
	return nil, errors.New("not found")
}
