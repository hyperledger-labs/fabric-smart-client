/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"context"
	"runtime/debug"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// RunViewNow invokes the Call function of the given view.
// The view runs under the go context of parent; to run it under another one, wrap parent with WrapContext.
func RunViewNow(parent ParentContext, v view.View, opts ...view.RunViewOption) (res any, err error) {
	options, err := view.CompileRunViewOptions(opts...)
	if err != nil {
		return nil, errors.Wrap(err, "failed compiling options")
	}
	var initiator view.View
	if options.AsInitiator {
		initiator = v
	}

	goContext := parent.Context()

	logger.DebugfContext(goContext, "Start view %s", view.GetName(v))
	newCtx, span := parent.StartSpanFrom(goContext, view.GetName(v), tracing.WithAttributes(
		tracing.String(ViewLabel, view.GetIdentifier(v)),
		tracing.String(InitiatorViewLabel, view.GetIdentifier(initiator)),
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

			err = errors.Wrapf(view.ErrViewExecutionFailed, "caught panic: %v", r)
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
func RunView(ctx context.Context, viewCtx view.Context, v view.View, opts ...view.RunViewOption) {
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
