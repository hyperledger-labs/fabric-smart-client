/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// ParentContext models the functions required by a parent context.
// It is mutable, so a view run on any context derived from it can register
// services and reset sessions on the root context.
//
//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/parent_context.go -fake-name ParentContext . ParentContext
type ParentContext interface {
	DisposableContext
	view.MutableContext
	// Cleanup calls all error callbacks registered in this context.
	Cleanup()
	// PutSession registers a session with the given view and party in the context.
	PutSession(caller view.View, party view.Identity, session view.Session) error
	// PutSessionByID registers a session with the given ID and party in the context.
	PutSessionByID(viewID string, party view.Identity, session view.Session) error
	// StartSpanFrom starts a span named name as a child of the span in ctx.
	StartSpanFrom(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span)
}

// ChildContext is a view context with a parent.
// It allows the developer to override session and initiator.
// Its go context is the parent's, unless the Manager sets one for a responder.
// It also supports error callbacks.
type ChildContext struct {
	Parent ParentContext

	mu                 sync.RWMutex
	ctx                context.Context
	session            view.Session
	initiator          view.View
	errorCallbackFuncs []func()
}

// NewChildContextFromParent returns a new ChildContext from the given parent.
func NewChildContextFromParent(parentContext ParentContext) *ChildContext {
	return NewChildContext(parentContext, nil, nil, nil)
}

// NewChildContextFromParentAndSession returns a new ChildContext from the given parent and session.
func NewChildContextFromParentAndSession(parentContext ParentContext, session view.Session) *ChildContext {
	return NewChildContext(parentContext, session, nil, nil)
}

// NewChildContextFromParentAndInitiator returns a new ChildContext from the given parent and initiator view.
func NewChildContextFromParentAndInitiator(parentContext ParentContext, initiator view.View) *ChildContext {
	return NewChildContext(parentContext, nil, initiator, nil)
}

// NewChildContext returns a new ChildContext from the given arguments.
func NewChildContext(parentContext ParentContext, session view.Session, initiator view.View, errorCallbackFuncs ...func()) *ChildContext {
	return &ChildContext{Parent: parentContext, session: session, initiator: initiator, errorCallbackFuncs: errorCallbackFuncs}
}

func (w *ChildContext) StartSpanFrom(c context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return w.Parent.StartSpanFrom(c, name, opts...)
}

func (w *ChildContext) GetService(v any) (any, error) {
	return w.Parent.GetService(v)
}

func (w *ChildContext) PutService(v any) error {
	return w.Parent.PutService(v)
}

func (w *ChildContext) ID() string {
	return w.Parent.ID()
}

func (w *ChildContext) Me() view.Identity {
	return w.Parent.Me()
}

func (w *ChildContext) IsMe(id view.Identity) bool {
	return w.Parent.IsMe(id)
}

func (w *ChildContext) GetSession(caller view.View, party view.Identity, boundToViews ...view.View) (view.Session, error) {
	return w.Parent.GetSession(caller, party, boundToViews...)
}

func (w *ChildContext) Context() context.Context {
	if w.ctx == nil {
		return w.Parent.Context()
	}
	return w.ctx
}

func (w *ChildContext) Session() view.Session {
	if w.session == nil {
		return w.Parent.Session()
	}
	return w.session
}

func (w *ChildContext) ResetSessions() error {
	return w.Parent.ResetSessions()
}

func (w *ChildContext) Initiator() view.View {
	if w.initiator == nil {
		return w.Parent.Initiator()
	}
	return w.initiator
}

func (w *ChildContext) OnError(f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.errorCallbackFuncs = append(w.errorCallbackFuncs, f)
}

func (w *ChildContext) RunView(v view.View, opts ...view.RunViewOption) (res any, err error) {
	return RunViewNow(w, v, opts...)
}

func (w *ChildContext) Dispose() {
	if w.Parent != nil {
		w.Parent.Dispose()
	}
}

func (w *ChildContext) PutSession(caller view.View, party view.Identity, session view.Session) error {
	return w.Parent.PutSession(caller, party, session)
}

func (w *ChildContext) PutSessionByID(viewID string, party view.Identity, session view.Session) error {
	return w.Parent.PutSessionByID(viewID, party, session)
}

func (w *ChildContext) Cleanup() {
	w.mu.RLock()
	logger.Debugf("cleaning up child context [%s][%d]", w.ID(), len(w.errorCallbackFuncs))
	funcs := make([]func(), len(w.errorCallbackFuncs))
	copy(funcs, w.errorCallbackFuncs)
	w.mu.RUnlock()

	for _, callbackFunc := range funcs {
		w.safeInvoke(callbackFunc)
	}
}

func (*ChildContext) safeInvoke(f func()) {
	defer func() {
		if r := recover(); r != nil {
			logger.Debugf("function [%s] panicked [%s]", f, r)
		}
	}()
	f()
}
