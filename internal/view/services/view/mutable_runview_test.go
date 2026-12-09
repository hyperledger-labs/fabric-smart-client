/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	internalviewmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

type runningViewService struct{}

// TestRunViewMutableContext checks that a view run by RunView can register a
// service and reset sessions on the context it is given, with and without
// WithSameContext and when nested.
func TestRunViewMutableContext(t *testing.T) {
	t.Parallel()

	run := func(ctx view.Context, call func(view.Context) (any, error), opts ...view.RunViewOption) {
		t.Helper()
		_, err := ctx.RunView(nil, append([]view.RunViewOption{view.WithViewCall(call)}, opts...)...)
		require.NoError(t, err)
	}
	nested := func(call func(view.Context) (any, error)) func(view.Context) (any, error) {
		return func(c view.Context) (any, error) { return c.RunView(nil, view.WithViewCall(call)) }
	}

	for name, wrap := range map[string]func(*internalview.Context, func(view.Context) (any, error)){
		"child":        func(c *internalview.Context, f func(view.Context) (any, error)) { run(c, f) },
		"same context": func(c *internalview.Context, f func(view.Context) (any, error)) { run(c, f, view.WithSameContext()) },
		"nested":       func(c *internalview.Context, f func(view.Context) (any, error)) { run(c, nested(f)) },
	} {
		t.Run(name+"/PutService", func(t *testing.T) {
			t.Parallel()
			root := newRootContext(t)
			wrap(root, func(c view.Context) (any, error) {
				mc, ok := c.(view.MutableContext)
				require.True(t, ok, "%T is not a MutableContext", c)
				require.NoError(t, mc.PutService(&runningViewService{}))
				_, err := c.GetService(reflect.TypeFor[*runningViewService]())
				require.NoError(t, err)
				return nil, nil
			})
		})
		t.Run(name+"/ResetSessions", func(t *testing.T) {
			t.Parallel()
			root := newRootContext(t)
			session := &viewmock.Session{}
			session.InfoReturns(view.SessionInfo{ID: "s1"})
			require.NoError(t, root.PutSessionByID("v", view.Identity("bob"), session))
			wrap(root, func(c view.Context) (any, error) {
				mc, ok := c.(view.MutableContext)
				require.True(t, ok, "%T is not a MutableContext", c)
				return nil, mc.ResetSessions()
			})
			require.Equal(t, 1, session.CloseCallCount(), "ResetSessions did not close the session")
			root.Dispose()
			require.Equal(t, 1, session.CloseCallCount(), "Dispose closed a session ResetSessions should have dropped")
		})
		t.Run(name+"/ResetSessions keeps the default session", func(t *testing.T) {
			t.Parallel()
			session := &viewmock.Session{}
			session.InfoReturns(view.SessionInfo{ID: "s1", Caller: view.Identity("alice")})
			root, err := internalview.NewContext(t.Context(), viewservice.NewServiceProvider(), "ctx", nil, &internalviewmock.EndpointService{}, &internalviewmock.IdentityProvider{}, nil, session, view.Identity("alice"), emptyTracer, nil)
			require.NoError(t, err)
			wrap(root, func(c view.Context) (any, error) {
				return nil, c.(view.MutableContext).ResetSessions()
			})
			require.Zero(t, session.CloseCallCount(), "ResetSessions closed the default session")
			require.Equal(t, session, root.Session())
		})
	}
}

func newRootContext(t *testing.T) *internalview.Context {
	t.Helper()
	ctx, err := internalview.NewContextForInitiator("ctx", t.Context(), viewservice.NewServiceProvider(), nil, &internalviewmock.EndpointService{}, &internalviewmock.IdentityProvider{}, nil, &DummyView{}, emptyTracer, nil)
	require.NoError(t, err)
	return ctx
}
