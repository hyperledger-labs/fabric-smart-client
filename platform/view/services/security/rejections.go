/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package security records data a node refused from remote peers because it
// failed a security check.
package security

import (
	"context"
	"sync"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
)

var logger = logging.MustGetLogger()

// Kind names the security check a rejected input failed. It is the value of
// the kind label of the rejections counter. The view platform declares the
// kinds of its own checks; a platform built on it declares the kinds of its
// checks next to them.
type Kind string

const (
	// KindBindingRefused is a binding the binding store refused to store.
	KindBindingRefused Kind = "binding_refused"
	// KindBindingConflict is a binding that conflicts with an existing one.
	KindBindingConflict Kind = "binding_conflict"
	// KindUnauthorized is a first message whose sender a responder's authorizer refused.
	KindUnauthorized Kind = "unauthorized"
)

// logInterval is the minimum time between two warn lines for the same kind.
const logInterval = time.Second

// Rejections counts security rejections by kind and logs them at warn level.
// Remote peers control the rate of rejections, so it writes at most one warn
// line per kind per second; the counter counts every rejection. It is safe for
// concurrent use.
type Rejections struct {
	counter metrics.Counter

	mu     sync.Mutex
	logged map[Kind]time.Time

	// now and warnf are replaced by tests.
	now   func() time.Time
	warnf func(ctx context.Context, template string, args ...any)
}

// NewRejections returns a Rejections that reports its counter to p. A nil p
// discards the counts.
func NewRejections(p metrics.Provider) *Rejections {
	if p == nil {
		p = &disabled.Provider{}
	}
	return &Rejections{
		counter: p.NewCounter(metrics.CounterOpts{
			Name:       "rejections",
			Help:       "The number of inputs from remote peers rejected by a security check, by kind",
			LabelNames: []string{"kind"},
		}),
		logged: map[Kind]time.Time{},
		now:    time.Now,
		warnf:  logger.WarnfContext,
	}
}

// Rejection is one input that failed a security check, as Rejections.Report
// records it. Rejections, by contrast, is the service that counts and logs them.
type Rejection struct {
	// Kind is the check the input failed.
	Kind Kind
	// Peer is the peer the input came from; nil when it is not known.
	Peer view.Identity
	// Ref identifies the rejected input, such as a transaction ID; the warn line
	// quotes it. Empty when there is nothing to identify.
	Ref string
	// Reason says why the input was rejected. It must not contain
	// attacker-controlled bytes beyond Ref.
	Reason string
}

// Report records rej. On a nil Rejections it reports to the shared instance that
// discards its counts.
func (r *Rejections) Report(ctx context.Context, rej Rejection) {
	if r == nil {
		r = fallback
	}
	r.counter.With("kind", string(rej.Kind)).Add(1)

	r.mu.Lock()
	now := r.now()
	last, ok := r.logged[rej.Kind]
	shouldLog := !ok || now.Sub(last) >= logInterval
	if shouldLog {
		r.logged[rej.Kind] = now
	}
	r.mu.Unlock()

	if shouldLog {
		r.warnf(ctx, "security rejection [%s] from peer [%s] for %q: %s", rej.Kind, rej.Peer, rej.Ref, rej.Reason)
	}
}

// fallback is shared by every GetRejections call that finds no registered
// instance, so its warn-log rate limit holds across those callers.
var fallback = NewRejections(nil)

// GetRejections returns the Rejections registered in sp, or a shared instance
// that discards its counts when none is registered, so callers can always report.
func GetRejections(sp view.ServiceProvider) *Rejections {
	if r, err := lookup.Get[*Rejections](sp); err == nil {
		return r
	}
	return fallback
}
