/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"context"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Initiate initiates a new protocol whose initiator's view is the passed one.
// The execution happens in a freshly created context.
// This is a shortcut for `viewservice.GetManager(viewCtx).InitiateView(viewCtx.Context(), initiator)`.
func Initiate(viewCtx view.Context, initiator view.View) (any, error) {
	m, err := GetManager(viewCtx)
	if err != nil {
		return nil, err
	}
	return m.InitiateView(viewCtx.Context(), initiator)
}

// WrapContext returns a view context whose Context is ctx and whose other methods are
// viewCtx's, so that WrapContext(ctx, viewCtx).RunView(v) runs v in a child context under ctx.
// It panics if viewCtx is not a context the view manager created, or one derived from it.
func WrapContext(ctx context.Context, viewCtx view.Context) view.Context {
	return internalview.WrapContext(ctx, viewCtx)
}

// RunView runs passed view within the passed context and using the passed options in a separate goroutine.
// The view runs in a child context of viewCtx whose go context is ctx, or in viewCtx
// itself with that go context if WithSameContext is passed; callers own its
// deadline and cancellation. viewCtx must be a context the view manager created, or one
// derived from it; otherwise RunView logs an error and does not run the view.
func RunView(ctx context.Context, viewCtx view.Context, v view.View, opts ...view.RunViewOption) {
	internalview.RunView(ctx, viewCtx, v, opts...)
}
