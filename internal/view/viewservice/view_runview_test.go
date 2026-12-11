/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/goleak"

	iviewservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// newParent returns a ParentContext mock whose spans start from the passed go context, as
// RunViewNow expects.
func newParent() *iviewservicemock.ParentContext {
	parent := &iviewservicemock.ParentContext{}
	parent.ContextReturns(context.Background())
	parent.StartSpanFromStub = func(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
		return ctx, trace.SpanFromContext(ctx)
	}
	return parent
}

// TestRunView_CancelStopsAsyncRun asserts that cancelling the context passed
// to the package-level RunView causes the goroutine running the view
// asynchronously to observe cancellation and stop.
func TestRunView_CancelStopsAsyncRun(t *testing.T) { //nolint:paralleltest // uses goleak.VerifyNone; must run serially
	defer goleak.VerifyNone(t)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	v := &viewmock.View{}
	v.CallStub = func(viewCtx view.Context) (any, error) {
		<-viewCtx.Context().Done()
		close(done)
		return nil, nil
	}

	viewservice.RunView(ctx, newParent(), v)

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunView goroutine did not observe context cancellation")
	}
}

// TestRunView_PreservesChildContextOptions asserts that the view runs in a child view
// context, so options that configure it keep their meaning. The mock pingpong integration
// test starts its responder view as RunView(ctx, c.ViewCtx, v, view.AsResponder(right)) and
// needs viewCtx.Session() to be right.
func TestRunView_PreservesChildContextOptions(t *testing.T) { //nolint:paralleltest // uses goleak.VerifyNone; must run serially
	defer goleak.VerifyNone(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	session := &viewmock.Session{}
	type observed struct {
		session view.Session
		ctxDone <-chan struct{}
	}
	got := make(chan observed, 1)

	v := &viewmock.View{}
	v.CallStub = func(viewCtx view.Context) (any, error) {
		got <- observed{session: viewCtx.Session(), ctxDone: viewCtx.Context().Done()}
		return nil, nil
	}

	viewservice.RunView(ctx, newParent(), v, view.AsResponder(session))

	var o observed
	select {
	case o = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("RunView never ran the view")
	}

	if o.session != session {
		t.Error("RunView must preserve the session set by view.AsResponder")
	}
	if o.ctxDone != ctx.Done() {
		t.Error("RunView must run the view under the supplied go context")
	}
}
