/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"context"
	"runtime/debug"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// ViewContext is an alias for view.Context.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/context.go -fake-name Context . ViewContext
type ViewContext = view.Context

// View is an alias for view.View.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/view.go -fake-name View . View
type View = view.View

// RunCall is a shortcut for `viewCtx.RunView(nil, view.WithViewCall(v))` and can be used to run a view call in a given context.
func RunCall(viewCtx view.Context, v func(viewCtx view.Context) (any, error)) (any, error) {
	return viewCtx.RunView(
		nil,
		view.WithViewCall(v),
	)
}

// Initiate initiates a new protocol whose initiator's view is the passed one.
// The execution happens in a freshly created context.
// This is a shortcut for `view.GetManager(viewCtx).InitiateView(viewCtx.Context(), initiator)`.
func Initiate(viewCtx view.Context, initiator View) (any, error) {
	m, err := GetManager(viewCtx)
	if err != nil {
		return nil, err
	}
	return m.InitiateView(viewCtx.Context(), initiator)
}

// AsResponder can be used by an initiator to behave temporarily as a responder.
// Recall that a responder is characterized by having a default session (`viewCtx.Session()`) established by an initiator.
func AsResponder(viewCtx view.Context, session view.Session, v func(viewCtx view.Context) (any, error)) (any, error) {
	return viewCtx.RunView(
		nil,
		view.WithViewCall(v),
		view.AsResponder(session),
	)
}

// AsInitiatorCall can be used by a responder to behave temporarily as an initiator.
// Recall that an initiator is characterized by having an initiator (`viewCtx.Initiator()`) set when the initiator is instantiated.
// AsInitiatorCall sets viewCtx.Initiator() to the passed initiator, and executes the passed view call.
func AsInitiatorCall(viewCtx view.Context, initiator View, v func(viewCtx view.Context) (any, error)) (any, error) {
	return viewCtx.RunView(
		initiator,
		view.WithViewCall(v),
		view.AsInitiator(),
	)
}

// AsInitiatorView can be used by a responder to behave temporarily as an initiator.
// Recall that an initiator is characterized by having an initiator (`viewCtx.Initiator()`) set when the initiator is instantiated.
// AsInitiatorView sets context.Initiator() to the passed initiator, and executes it.
func AsInitiatorView(viewCtx view.Context, initiator View) (any, error) {
	return viewCtx.RunView(
		initiator,
		view.AsInitiator(),
	)
}

// RunViewNow invokes the Call function of the given view.
// The view runs under the go context of parent; to run it under another one, wrap parent with WrapContext.
func RunViewNow(parent ParentContext, v View, opts ...view.RunViewOption) (res any, err error) {
	options, err := view.CompileRunViewOptions(opts...)
	if err != nil {
		return nil, errors.Wrap(err, "failed compiling options")
	}
	var initiator View
	if options.AsInitiator {
		initiator = v
	}

	goContext := parent.Context()

	logger.DebugfContext(goContext, "Start view %s", GetName(v))
	newCtx, span := parent.StartSpanFrom(goContext, GetName(v), tracing.WithAttributes(
		tracing.String(ViewLabel, GetIdentifier(v)),
		tracing.String(InitiatorViewLabel, GetIdentifier(initiator)),
	), trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()

	var cc ParentContext
	if options.SameContext {
		cc = WrapContext(newCtx, parent)
	} else {
		if options.AsInitiator {
			cc = NewChildContextFromParentAndInitiator(WrapContext(newCtx, parent), initiator)
			// register options.Session under initiator
			contextSession := parent.Session()
			if contextSession == nil {
				return nil, errors.WithMessage(ErrContextConversionFailed, "cannot convert a non-responder context to an initiator context")
			}
			if err := cc.PutSession(initiator, contextSession.Info().Caller, contextSession); err != nil {
				return nil, errors.Wrapf(err, "failed registering default session as initiated by [%s:%s]", initiator, contextSession.Info().Caller)
			}
		} else {
			cc = NewChildContext(WrapContext(newCtx, parent), options.Session, initiator)
		}
	}

	defer func() {
		if r := recover(); r != nil {
			cc.Cleanup()
			res = nil

			logger.Errorf("caught panic while running view with [%v][%s]", r, debug.Stack())

			err = errors.Wrapf(ErrViewExecutionFailed, "caught panic: %v", r)
		}
	}()

	if v == nil && options.Call == nil {
		return nil, errors.WithMessage(ErrInvalidView, "no view passed")
	}
	if options.Call != nil {
		res, err = options.Call(cc)
	} else {
		res, err = v.Call(cc)
	}
	span.SetAttributes(attribute.Bool(SuccessLabel, err == nil))
	if err != nil {
		cc.Cleanup()
		return nil, err
	}
	return res, err
}

// RunView runs passed view within the passed context and using the passed options in a separate goroutine.
// The view runs in a child context of viewCtx whose go context is ctx, or in viewCtx
// itself with that go context if WithSameContext is passed; callers own its
// deadline and cancellation. viewCtx must be a ParentContext, see WrapContext; otherwise
// RunView logs an error and does not run the view.
func RunView(ctx context.Context, viewCtx view.Context, v View, opts ...view.RunViewOption) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("view not run: %v", r)
		}
	}()
	wrapped := WrapContext(ctx, viewCtx)
	go func() { //nolint:contextcheck // ctx reaches the view through wrapped, whose Context returns it
		defer func() {
			if r := recover(); r != nil {
				logger.Debugf("panic in RunView: %v", r)
			}
		}()
		_, err := wrapped.RunView(v, opts...)
		if err != nil {
			logger.Errorf("failed to run view: %s", err)
		}
	}()
}
