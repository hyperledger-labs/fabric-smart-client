/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/tlsgen"
	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	internalviewmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	viewapi "github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// named returns an authorizer, a func and so not comparable, whose error is name.
func named(name string) viewapi.AuthorizerFunc {
	return func(context.Context, viewapi.Identity) error { return errors.New(name) }
}

// responderLookup is implemented by viewservice.Registry and internalview.Manager.
type responderLookup interface {
	ResponderForCaller(string, string) (viewapi.View, viewapi.Identity, viewapi.ResponderAuthorizer, error)
}

// lookup returns the responder, identity and authorizer name ("" for none) registered for caller.
func lookup(t *testing.T, r responderLookup, caller string) (viewapi.View, viewapi.Identity, string) {
	t.Helper()
	v, id, a, err := r.ResponderForCaller("", caller)
	require.NoError(t, err)
	if a == nil {
		return v, id, ""
	}
	return v, id, a.Authorize(t.Context(), nil).Error()
}

// One responder serves two initiators, each with its own identity and authorizer.
func TestRegistry_PerInitiatorOptions(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	resp := &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(resp, "initA", viewservice.WithIdentity(viewapi.Identity("idA")), viewservice.WithAuthorizer(named("a"))))
	require.NoError(t, r.RegisterResponderWithOptions(resp, "initB", viewservice.WithIdentity(viewapi.Identity("idB")), viewservice.WithAuthorizer(named("b"))))

	v, id, a := lookup(t, r, "initA")
	require.Same(t, resp, v)
	require.Equal(t, viewapi.Identity("idA"), id)
	require.Equal(t, "a", a)
	v, id, a = lookup(t, r, "initB")
	require.Same(t, resp, v)
	require.Equal(t, viewapi.Identity("idB"), id)
	require.Equal(t, "b", a)
}

// A re-registration without an authorizer keeps the initiator's authorizer; one with an
// authorizer replaces it; the responder and identity are always replaced.
func TestRegistry_ReregistrationKeepsAuthorizer(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	first, second := &viewmock.View{}, &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(first, "init", viewservice.WithAuthorizer(named("a"))))

	require.NoError(t, r.RegisterResponderWithIdentity(second, viewapi.Identity("id2"), "init"))
	v, id, a := lookup(t, r, "init")
	require.Same(t, second, v)
	require.Equal(t, viewapi.Identity("id2"), id)
	require.Equal(t, "a", a)

	require.NoError(t, r.RegisterResponderWithOptions(first, "init", viewservice.WithAuthorizer(named("b"))))
	v, id, a = lookup(t, r, "init")
	require.Same(t, first, v)
	require.True(t, id.IsNone(), "identity is replaced")
	require.Equal(t, "b", a)
}

// funcView is a view type that is not comparable.
type funcView func(viewapi.Context) (any, error)

func (f funcView) Call(c viewapi.Context) (any, error) { return f(c) }

// Registering a non-comparable responder again for an initiator does not panic, and a
// responder is not returned as an initiator view.
func TestRegistry_ReregistrationOfNonComparableView(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	resp := funcView(func(viewapi.Context) (any, error) { return nil, nil })
	for range 3 {
		require.NoError(t, r.RegisterResponder(resp, "init"))
	}
	v, err := r.GetResponder("init")
	require.NoError(t, err)
	require.NotNil(t, v)
	_, err = r.GetView(viewapi.GetIdentifier(resp))
	require.ErrorIs(t, err, viewservice.ErrViewNotFound)
}

// The manager finds the responders registered in its registry.
func TestManager_ResponderForCaller(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	m := internalview.NewManager(&internalviewmock.IdentityProvider{}, r, nil, nil, nil)
	resp := &viewmock.View{}
	require.NoError(t, r.RegisterResponderWithOptions(resp, "init", viewservice.WithIdentity(viewapi.Identity("id")), viewservice.WithAuthorizer(named("a"))))
	v, id, a := lookup(t, m, "init")
	require.Same(t, resp, v)
	require.Equal(t, viewapi.Identity("id"), id)
	require.Equal(t, "a", a)
	_, _, _, err := m.ResponderForCaller("", "other")
	require.ErrorIs(t, err, viewapi.ErrResponderNotFound)
}

// A view registered with an empty initiator cannot have an authorizer.
func TestRegistry_AuthorizerNeedsInitiator(t *testing.T) {
	t.Parallel()
	r := viewservice.NewRegistry()
	require.Error(t, r.RegisterResponderWithOptions(&viewmock.View{}, "", viewservice.WithAuthorizer(named("a"))))
	_, err := r.GetView(viewapi.GetIdentifier(&viewmock.View{}))
	require.ErrorIs(t, err, viewservice.ErrViewNotFound)
}

// testCert returns a CA certificate in PEM, and the same certificate in another PEM encoding:
// with a header and text around the block.
func testCert(t *testing.T, name string) (cert, other viewapi.Identity) {
	t.Helper()
	ca, err := tlsgen.NewCA()
	require.NoError(t, err)
	cert = ca.CertBytes()
	block, _ := pem.Decode(cert)
	require.NotNil(t, block)
	block.Headers = map[string]string{"Note": name}
	other = append([]byte("issued for "+name+"\n"), pem.EncodeToMemory(block)...)
	return cert, other
}

func TestAllowIdentities(t *testing.T) {
	t.Parallel()
	alice, aliceOther := testCert(t, "alice")
	bob, _ := testCert(t, "bob")
	auth := viewapi.AllowIdentities(alice, viewapi.Identity("server"))

	require.NoError(t, auth.Authorize(t.Context(), alice))
	require.NoError(t, auth.Authorize(t.Context(), aliceOther), "another encoding of an allowed certificate")
	require.NoError(t, auth.Authorize(t.Context(), viewapi.Identity("server")), "an identity that is not a certificate")
	require.ErrorIs(t, auth.Authorize(t.Context(), bob), viewapi.ErrDenied)
	require.ErrorIs(t, auth.Authorize(t.Context(), nil), viewapi.ErrDenied)
	require.ErrorIs(t, auth.Authorize(t.Context(), viewapi.Identity{}), viewapi.ErrDenied)

	// An empty identity in the list admits nobody, the empty caller included.
	require.ErrorIs(t, viewapi.AllowIdentities(nil).Authorize(t.Context(), nil), viewapi.ErrDenied)
	require.ErrorIs(t, viewapi.AllowIdentities().Authorize(t.Context(), alice), viewapi.ErrDenied)
}
