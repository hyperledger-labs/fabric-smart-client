/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"context"
)

// RunViewOptions models the options to run a view
type RunViewOptions struct {
	// Session is the default session of the child context the view runs in; nil keeps the
	// calling context's default session. AsInitiator and SameContext ignore it.
	Session Session
	// AsInitiator makes the view the initiator of its child context, and the calling
	// context's default session the view's session with the caller; the calling context must
	// have a default session.
	AsInitiator bool
	// Call, if set, runs instead of the view's Call.
	Call func(Context) (any, error)
	// SameContext runs the view in the calling context instead of a child context.
	SameContext bool
}

// CompileRunViewOptions applies opts to empty RunViewOptions and returns them, or the first
// option's error. It exists for implementations of [Context], whose RunView reads the options
// it is passed.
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

// MutableContext models a mutable context
type MutableContext interface {
	// ResetSessions closes and forgets every session registered in this context, except the
	// default session, which stays open
	ResetSessions() error
	// PutService registers a service in this context
	PutService(v any) error
}

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o ../../internal/view/mock/context.go -fake-name Context . Context

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o ../../internal/view/mock/service_provider.go -fake-name ServiceProvider . ServiceProvider

// ServiceProvider returns the services registered with a node.
type ServiceProvider interface {
	// GetService returns a registered service that matches v: one assignable to the type of
	// v, or to the interface v points to when v is a pointer to an interface, as with
	// new(MyService). A reflect.Type v, such as reflect.TypeFor[MyService](), is matched as
	// that type. It returns an error wrapping [ErrServiceNotFound] when no service matches.
	GetService(v any) (any, error)
}

// Context gives a view information about the environment in which it is in execution.
//
// Implemented by FSC only; methods may be added in minor releases.
type Context interface {
	ServiceProvider

	// ID returns the identifier of this context
	ID() string

	// RunView runs the passed view on input this context.
	// It may be called from several goroutines at once. Each call runs the view in a child
	// context with its own error callbacks, unless WithSameContext is passed.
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

	// Session returns the session created to respond to a
	// remote party, nil if the context was created
	// not to respond to a remote call
	Session() Session

	// Context returns the Go context of the running view. It carries the view's span, so
	// trace.SpanFromContext(ctx.Context()) returns it, and a span started from it is a child
	// of it.
	Context() context.Context

	// OnError appends to passed callback function to the list of functions called when
	// the current execution return an error or panic.
	// This is useful to release resources.
	OnError(callback func())
}
