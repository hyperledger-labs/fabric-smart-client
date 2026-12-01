/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

// RunViewOptions models the options to run a view
type RunViewOptions struct {
	Session     Session
	AsInitiator bool
	Call        func(Context) (any, error)
	SameContext bool
	Ctx         context.Context
}

// CompileRunViewOptions compiles a set of RunViewOption to a RunViewOptions
func CompileRunViewOptions(opts ...RunViewOption) (*RunViewOptions, error) {
	txOptions := &RunViewOptions{}
	for _, opt := range opts {
		if err := opt(txOptions); err != nil {
			return nil, err
		}
	}
	return txOptions, nil
}

// RunViewOption models a function that set options to run a view
type RunViewOption func(*RunViewOptions) error

// AsResponder sets the context's session to the passed session
func AsResponder(session Session) RunViewOption {
	return func(o *RunViewOptions) error {
		o.Session = session
		return nil
	}
}

// AsInitiator tells the context to initialize the initiator to the executing view
func AsInitiator() RunViewOption {
	return func(o *RunViewOptions) error {
		o.AsInitiator = true
		return nil
	}
}

// WithViewCall sets the Call function to invoke. When specified, it overrides all options and arguments passing a view
func WithViewCall(f func(Context) (any, error)) RunViewOption {
	return func(o *RunViewOptions) error {
		o.Call = f
		return nil
	}
}

// WithSameContext is used to reuse the view context
func WithSameContext() RunViewOption {
	return func(o *RunViewOptions) error {
		o.SameContext = true
		return nil
	}
}

// WithContext is used to pass a different context.Context to the view.
// It includes the effect of WithSameContext as well.
//
// If you only want to override the go context without also reusing the caller's
// view context, use WithGoContext instead.
func WithContext(ctx context.Context) RunViewOption {
	return func(o *RunViewOptions) error {
		o.SameContext = true
		o.Ctx = ctx
		return nil
	}
}

// WithGoContext is used to pass a different context.Context to the view, without
// the SameContext side effect of WithContext. The view still runs in a child view
// context, so options such as AsResponder and AsInitiator keep their meaning.
func WithGoContext(ctx context.Context) RunViewOption {
	return func(o *RunViewOptions) error {
		o.Ctx = ctx
		return nil
	}
}

// MutableContext models a mutable context
type MutableContext interface {
	// ResetSessions closes and forgets every session registered in this context, except the
	// default session, which stays open
	ResetSessions() error
	// PutService registers a service in this context
	PutService(v any) error
}

// SpanStarter creates new spans
type SpanStarter interface {
	// StartSpanFrom creates a new child span from the passed context
	StartSpanFrom(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span)
}

// Context gives a view information about the environment in which it is in execution
type Context interface {
	SpanStarter

	// GetService returns an instance of the given type
	GetService(v any) (any, error)

	// ID returns the identifier of this context
	ID() string

	// RunView runs the passed view on input this context.
	// It may be called from several goroutines at once. Each call runs the view in a child
	// context with its own error callbacks, unless WithSameContext or WithContext is passed.
	// The views share this context's sessions, which GetSession caches by caller view type
	// and remote node, so views running at the same time need a caller view type or a remote
	// node of their own.
	RunView(view View, opts ...RunViewOption) (any, error)

	// Me returns the identity bound to this context
	Me() Identity

	// IsMe returns true if the passed identity is an alias
	// of the identity bound to this context, false otherwise
	IsMe(id Identity) bool

	// Initiator returns the View that initiate a call
	Initiator() View

	// GetSession returns a session to the passed remote party for the given view caller.
	// Sessions are cached by the caller view's type and the party, so a later call with the same
	// type and party, from this view or a child view, returns the same session while it is open;
	// a closed session is replaced by a new one.
	// The session can be bound to other caller views by passing them as additional parameters.
	GetSession(caller View, party Identity, boundToViews ...View) (Session, error)

	// GetSessionByID returns a session to the passed remote party and id.
	// Caching may be used.
	GetSessionByID(id string, party Identity) (Session, error)

	// Session returns the session created to respond to a
	// remote party, nil if the context was created
	// not to respond to a remote call
	Session() Session

	// Context return the associated context.Ctx
	Context() context.Context

	// OnError appends to passed callback function to the list of functions called when
	// the current execution return an error or panic.
	// This is useful to release resources.
	OnError(callback func())
}
