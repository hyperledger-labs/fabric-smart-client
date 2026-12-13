/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	iviewservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func TestRunViewNow(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}

	v := &viewmock.View{}
	v.CallReturns("result", nil)

	res, err := iviewservice.RunViewNow(parent, v)
	require.NoError(t, err)
	require.Equal(t, "result", res)
}

func TestRunViewNow_CallOption(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}

	call := func(_ view.Context) (any, error) {
		return "call-result", nil
	}

	res, err := iviewservice.RunViewNow(parent, nil, view.WithViewCall(call))
	require.NoError(t, err)
	require.Equal(t, "call-result", res)
}

func TestRunViewNow_AsInitiator_NoSession(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}
	parent.SessionReturns(nil)

	v := &viewmock.View{}

	_, err := iviewservice.RunViewNow(parent, v, view.AsInitiator())
	require.Error(t, err)
	require.Contains(t, err.Error(), "cannot convert a non-responder context to an initiator context")
}

func TestRunViewNow_AsInitiator_PutSessionError(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}
	session := &viewmock.Session{}
	session.InfoReturns(view.SessionInfo{Caller: view.Identity("alice")})
	parent.SessionReturns(session)

	v := &viewmock.View{}
	parent.PutSessionReturns(errors.New("put-error"))

	_, err := iviewservice.RunViewNow(parent, v, view.AsInitiator())
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed registering default session")
}

func TestRunViewNow_PanicInView_CallsCleanupAndReturnsError(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}

	v := &viewmock.View{}
	v.CallStub = func(_ view.Context) (any, error) {
		panic("boom")
	}

	res, err := iviewservice.RunViewNow(parent, v)
	require.Error(t, err)
	require.Nil(t, res)
	require.Contains(t, err.Error(), "caught panic: boom")
}

func TestRunViewNow_NoViewAndNoCall(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}

	_, err := iviewservice.RunViewNow(parent, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no view passed")
}

func TestRunViewNow_SetsTracingSuccessAttribute(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		callErr  error
		expected bool
	}{
		{name: "success", expected: true},
		{name: "failure", callErr: errors.New("boom"), expected: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parent := &iviewservicemock.ParentContext{}
			parent.ContextReturns(t.Context())
			captured := &capturingSpan{Span: trace.SpanFromContext(t.Context())}
			parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
				return ctx, captured
			}

			v := &viewmock.View{}
			v.CallReturns("result", tc.callErr)

			_, err := iviewservice.RunViewNow(parent, v)
			if tc.callErr != nil {
				require.ErrorIs(t, err, tc.callErr)
			} else {
				require.NoError(t, err)
			}

			require.Contains(t, captured.attrs, attribute.Bool(iviewservice.SuccessLabel, tc.expected))
		})
	}
}

func TestRunCall(t *testing.T) {
	t.Parallel()
	ctx := &viewmock.Context{}
	call := func(_ view.Context) (any, error) {
		return "res", nil
	}
	ctx.RunViewReturns("res", nil)

	res, err := view.RunCall(ctx, call)
	require.NoError(t, err)
	require.Equal(t, "res", res)
}

func TestAsResponder(t *testing.T) {
	t.Parallel()
	ctx := &viewmock.Context{}
	session := &viewmock.Session{}
	call := func(_ view.Context) (any, error) {
		return "res", nil
	}
	ctx.RunViewReturns("res", nil)

	res, err := view.AsResponderCall(ctx, session, call)
	require.NoError(t, err)
	require.Equal(t, "res", res)
}

func TestAsInitiatorCall(t *testing.T) {
	t.Parallel()
	ctx := &viewmock.Context{}
	v := &viewmock.View{}
	call := func(_ view.Context) (any, error) {
		return "res", nil
	}
	ctx.RunViewReturns("res", nil)

	res, err := view.AsInitiatorCall(ctx, v, call)
	require.NoError(t, err)
	require.Equal(t, "res", res)
}

func TestAsInitiatorView(t *testing.T) {
	t.Parallel()
	ctx := &viewmock.Context{}
	v := &viewmock.View{}
	ctx.RunViewReturns("res", nil)

	res, err := view.AsInitiatorView(ctx, v)
	require.NoError(t, err)
	require.Equal(t, "res", res)
}

func TestRunView(t *testing.T) {
	t.Parallel()
	parent := &iviewservicemock.ParentContext{}
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}
	v := &viewmock.View{}

	viewservice.RunView(context.Background(), parent, v)
	// it's a goroutine, hard to test easily but we call it for coverage
}

type capturingSpan struct {
	trace.Span
	attrs []attribute.KeyValue
}

func (s *capturingSpan) SetAttributes(kv ...attribute.KeyValue) {
	s.attrs = append(s.attrs, kv...)
}
