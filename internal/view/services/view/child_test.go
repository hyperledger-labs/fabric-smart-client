/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	internalviewmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view/mock"
	viewapi "github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

func TestChildContext(t *testing.T) {
	t.Parallel()
	parent := &internalviewmock.ParentContext{}
	parent.IDReturns("parent-id")
	parent.MeReturns(viewapi.Identity("me"))
	parent.ContextReturns(context.Background())

	child := internalview.NewChildContextFromParent(parent)
	require.Equal(t, "parent-id", child.ID())
	require.Equal(t, viewapi.Identity("me"), child.Me())

	session := &viewmock.Session{}
	child2 := internalview.NewChildContextFromParentAndSession(parent, session)
	require.Equal(t, session, child2.Session())

	initiator := &viewmock.View{}
	child3 := internalview.NewChildContextFromParentAndInitiator(parent, initiator)
	require.Equal(t, initiator, child3.Initiator())

	child4 := internalview.NewChildContext(parent, session, initiator)
	require.Equal(t, session, child4.Session())
	require.Equal(t, initiator, child4.Initiator())

	// Test methods that delegate to parent
	child4.StartSpanFrom(context.Background(), "test")
	require.Equal(t, 1, parent.StartSpanFromCallCount())

	_, err := child4.GetService(reflect.TypeFor[string]())
	require.NoError(t, err)
	require.Equal(t, 1, parent.GetServiceCallCount())

	err = child4.PutService("test")
	require.NoError(t, err)
	require.Equal(t, 1, parent.PutServiceCallCount())

	child4.IsMe(viewapi.Identity("me"))
	require.Equal(t, 1, parent.IsMeCallCount())

	_, err = child4.GetSession(nil, viewapi.Identity("party"))
	require.NoError(t, err)
	require.Equal(t, 1, parent.GetSessionCallCount())

	_, err = child4.GetSessionByID("sid", viewapi.Identity("party"))
	require.NoError(t, err)
	require.Equal(t, 1, parent.GetSessionByIDCallCount())

	child4.Context()
	require.Equal(t, 1, parent.ContextCallCount())

	err = child4.ResetSessions()
	require.NoError(t, err)
	require.Equal(t, 1, parent.ResetSessionsCallCount())

	called := false
	child4.OnError(func() { called = true })
	child4.Cleanup()
	require.True(t, called)

	child4.Dispose()
	require.Equal(t, 1, parent.DisposeCallCount())

	err = child4.PutSession(nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, parent.PutSessionCallCount())

	err = child4.PutSessionByID("", nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, parent.PutSessionByIDCallCount())

	// Test Initiator when w.initiator is nil
	parent.InitiatorReturns(initiator)
	childNoInitiator := internalview.NewChildContextFromParent(parent)
	require.Equal(t, initiator, childNoInitiator.Initiator())

	// Test Session when w.session is nil
	parent.SessionReturns(session)
	childNoSession := internalview.NewChildContextFromParent(parent)
	require.Equal(t, session, childNoSession.Session())

	// Test safeInvoke panic
	child.Cleanup() // no error funcs
	child.OnError(func() { panic("boom") })
	child.Cleanup() // should not panic
}
