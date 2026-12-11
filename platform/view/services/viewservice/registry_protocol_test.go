/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	internalviewmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view/mock"
	viewapi "github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// pingInitiator declares the protocol pingpong/ping.
type pingInitiator struct{ viewmock.View }

func (*pingInitiator) Protocol() (component, name string) { return "pingpong", "ping" }

// movedPingInitiator is pingInitiator after it moved to another package.
type movedPingInitiator struct{ pingInitiator }

func TestRegistryProtocol(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	responder := &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(responder, &pingInitiator{}, viewservice.WithProtocol("pingpong", "ping")))

	moved := &movedPingInitiator{}
	got, _, _, err := r.ResponderForCaller("pingpong/ping", viewapi.GetIdentifier(moved))
	require.NoError(t, err)
	require.Same(t, responder, got, "found by name after the initiator type moved")

	got, _, _, err = r.ResponderForCaller("", viewapi.GetIdentifier(&pingInitiator{}))
	require.NoError(t, err)
	require.Same(t, responder, got, "an initiator without a name is still found by type path")

	got, _, _, err = r.ResponderForCaller("other/name", viewapi.GetIdentifier(&pingInitiator{}))
	require.NoError(t, err)
	require.Same(t, responder, got, "an unknown name falls back to the type path")

	// When the name and the type path resolve to different responders, the name wins: it carries
	// the responder and authorizer of the protocol, which a stale type-path registration must not
	// shadow.
	byName, byType := &viewmock.View{}, &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(byName, "app/X", viewservice.WithProtocol("a", "b")))
	require.NoError(t, r.RegisterResponder(byType, "app/Y"))
	got, _, _, err = r.ResponderForCaller("a/b", "app/Y")
	require.NoError(t, err)
	require.Same(t, byName, got, "the protocol name wins over the type path")

	_, _, _, err = r.ResponderForCaller("pingpong/pong", "app/Unknown")
	require.ErrorIs(t, err, viewapi.ErrResponderNotFound)

	// A type path that looks like a protocol name is not found as one.
	require.NoError(t, r.RegisterResponder(&viewmock.View{}, "main/initiator"))
	_, _, _, err = r.ResponderForCaller("main/initiator", "app/Unknown")
	require.ErrorIs(t, err, viewapi.ErrResponderNotFound)

	// A later registration for the initiator without WithProtocol keeps the name.
	other := &viewmock.View{}
	require.NoError(t, r.RegisterResponder(other, &pingInitiator{}))
	got, _, _, err = r.ResponderForCaller("pingpong/ping", "")
	require.NoError(t, err)
	require.Same(t, other, got)

	for _, opt := range []viewservice.ResponderOption{viewservice.WithProtocol("Ping", "x"), viewservice.WithProtocol("a/b", "c"), viewservice.WithProtocol("", "x")} {
		require.ErrorContains(t, r.RegisterResponderWithOptions(&viewmock.View{}, "app/I", opt), "invalid protocol name")
	}
	require.Error(t, r.RegisterResponderWithOptions(&viewmock.View{}, "", viewservice.WithProtocol("a", "b")), "a protocol needs an initiator")
}

// protocolSession records the protocol name GetSession sets.
type protocolSession struct {
	*viewmock.Session
	protocol string
}

func (s *protocolSession) SetProtocol(name string) { s.protocol = name }

// TestGetSessionSetsProtocol checks that a new session states the protocol of the view it is
// opened for, as bundled views do with Initiator() from a child context.
func TestGetSessionSetsProtocol(t *testing.T) {
	t.Parallel()
	resolver := &internalviewmock.EndpointService{}
	resolver.ResolverReturns(endpoint.NewResolver(endpoint.ResolverInfo{ID: viewapi.Identity("bob")}), []byte("pkid"), nil)
	sessionFactory := &internalviewmock.SessionFactory{}
	ctx, err := internalview.NewContextForInitiator("c", context.Background(), internalview.NewServiceProvider(), sessionFactory, resolver, &internalviewmock.IdentityProvider{}, nil, &pingInitiator{}, noop.NewTracerProvider().Tracer("empty"), nil)
	require.NoError(t, err)
	child := internalview.NewChildContextFromParent(ctx)

	named := &protocolSession{Session: &viewmock.Session{}}
	sessionFactory.NewSessionReturns(named, nil)
	_, err = child.GetSession(child.Initiator(), viewapi.Identity("bob"))
	require.NoError(t, err)
	require.Equal(t, "pingpong/ping", named.protocol)

	for v, party := range map[viewapi.View]string{&viewmock.View{}: "carol", &badProtocol{}: "dave"} {
		unnamed := &protocolSession{Session: &viewmock.Session{}}
		sessionFactory.NewSessionReturns(unnamed, nil)
		_, err = child.GetSession(v, viewapi.Identity(party))
		require.NoError(t, err)
		require.Empty(t, unnamed.protocol, "no name, or an invalid one, is not stated")
	}
}

type badProtocol struct{ viewmock.View }

func (*badProtocol) Protocol() (component, name string) { return "a/b", "c" }

// TestRegistryProtocolReplacement checks that re-registering never leaves a name reaching a
// responder or authorizer it no longer should.
func TestRegistryProtocolReplacement(t *testing.T) {
	t.Parallel()
	deny := viewapi.AuthorizerFunc(func(context.Context, viewapi.Identity) error { return viewapi.ErrDenied })

	// The initiator moves to another name: the old name is released.
	r := viewservice.NewRegistry()
	require.NoError(t, r.RegisterResponderWithOptions(&viewmock.View{}, "app/X", viewservice.WithProtocol("a", "b")))
	require.NoError(t, r.RegisterResponderWithOptions(&viewmock.View{}, "app/X", viewservice.WithProtocol("a", "c"), viewservice.WithAuthorizer(deny)))
	_, _, _, err := r.ResponderForCaller("a/b", "")
	require.ErrorIs(t, err, viewapi.ErrResponderNotFound, "the old name is gone")
	_, _, a, err := r.ResponderForCaller("a/c", "")
	require.NoError(t, err)
	require.NotNil(t, a)

	// Another initiator cannot take a name, and a default re-registration keeps the owner's.
	r = viewservice.NewRegistry()
	owner := &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(owner, "app/X", viewservice.WithProtocol("a", "b"), viewservice.WithAuthorizer(deny)))
	require.ErrorContains(t, r.RegisterResponderWithOptions(&viewmock.View{}, "app/Y", viewservice.WithProtocol("a", "b")), "registered for another initiator")
	again := &viewmock.View{}
	require.NoError(t, r.RegisterResponder(again, "app/X"))
	got, _, a, err := r.ResponderForCaller("a/b", "")
	require.NoError(t, err)
	require.Same(t, again, got)
	require.NotNil(t, a, "the re-registration keeps the authorizer")
	_, _, _, err = r.ResponderForCaller("", "app/Y")
	require.ErrorIs(t, err, viewapi.ErrResponderNotFound, "the refused registration left nothing behind")
}
