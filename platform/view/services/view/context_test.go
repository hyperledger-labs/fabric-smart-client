/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view_test

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/utils"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	viewservice "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

var emptyTracer = noop.NewTracerProvider().Tracer("empty")

type DummyView struct{}

func (*DummyView) Call(_ view.Context) (any, error) {
	return nil, nil
}

type Context interface {
	GetSession(f view.View, party view.Identity, aliases ...view.View) (view.Session, error)
	GetSessionByID(id string, party view.Identity) (view.Session, error)
}

func TestContext(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewServiceProvider()
	idProvider := &mock.IdentityProvider{}
	idProvider.DefaultIdentityReturns([]byte("alice"))
	resolver := &mock.EndpointService{}
	resolver.GetIdentityReturns([]byte("bob"), nil)
	session := &mock.Session{}
	session.InfoReturns(view.SessionInfo{ID: "s1", Caller: view.Identity("caller")})
	ctx, err := viewservice.NewContext(
		context.TODO(),
		registry,
		"pineapple",
		nil,
		resolver,
		idProvider,
		[]byte("charlie"),
		session,
		[]byte("caller"),
		emptyTracer,
		nil,
	)
	require.NoError(t, err)

	// Session
	require.Equal(t, session, ctx.Session())

	// Test NewContext with nil context
	_, err = viewservice.NewContext(nil, nil, "", nil, nil, nil, nil, nil, nil, nil, nil) //nolint:staticcheck
	require.Error(t, err)
	require.Contains(t, err.Error(), "ctx should not be nil")

	// Test NewContextForInitiator with nil context
	_, err = viewservice.NewContextForInitiator("", nil, nil, nil, nil, nil, nil, nil, nil, nil) //nolint:staticcheck
	require.Error(t, err)
	require.Contains(t, err.Error(), "ctx should not be nil")

	// Test Session with nil session
	ctxNoSession, _ := viewservice.NewContext(context.TODO(), registry, "p", nil, resolver, idProvider, nil, nil, nil, emptyTracer, nil)
	require.Nil(t, ctxNoSession.Session())

	// Id
	require.Equal(t, "pineapple", ctx.ID())

	// Caller
	require.Equal(t, view.Identity("caller"), ctx.Caller())

	// Identity
	id, err := ctx.Identity("bob")
	require.NoError(t, err)
	require.Equal(t, view.Identity("bob"), id)
	arg0, arg1 := resolver.GetIdentityArgsForCall(0)
	require.Equal(t, "bob", arg0)
	require.Nil(t, arg1)

	// Me
	require.Equal(t, view.Identity("charlie"), ctx.Me())

	// Ctx
	require.NotNil(t, ctx.Context())

	// OnError / Cleanup
	called := false
	ctx.OnError(func() { called = true })
	ctx.Cleanup()
	require.True(t, called)

	// PutService / GetService
	err = ctx.PutService("service")
	require.NoError(t, err)
	s, err := ctx.GetService(reflect.TypeFor[string]())
	require.NoError(t, err)
	require.Equal(t, "service", s)

	// GetService from registry
	err = registry.RegisterService(123)
	require.NoError(t, err)
	s2, err := ctx.GetService(reflect.TypeFor[int]())
	require.NoError(t, err)
	require.Equal(t, 123, s2)

	// IsMe
	lic := &mock.LocalIdentityChecker{}
	ctx, _ = viewservice.NewContext(context.TODO(), registry, "p", nil, resolver, idProvider, nil, nil, nil, emptyTracer, lic)
	lic.IsMeReturns(true)
	require.True(t, ctx.IsMe([]byte("me")))

	// StartSpan
	span := ctx.StartSpan("test")
	require.NotNil(t, span)

	// Initiator
	initiator := &mock.View{}
	ctx, _ = viewservice.NewContextForInitiator("p2", context.TODO(), registry, nil, resolver, idProvider, nil, initiator, emptyTracer, lic)
	require.Equal(t, initiator, ctx.Initiator())

	// RunView
	v := &mock.View{}
	v.CallReturns("view-result", nil)
	res, err := ctx.RunView(v)
	require.NoError(t, err)
	require.Equal(t, "view-result", res)

	// ResetSessions
	err = ctx.ResetSessions()
	require.NoError(t, err)

	// PutSession
	session2 := &mock.Session{}
	err = ctx.PutSession(v, []byte("party"), session2)
	require.NoError(t, err)

	// Dispose
	sessionFactory := &mock.SessionFactory{}
	responderSession := &mock.Session{}
	responderSession.InfoReturns(view.SessionInfo{ID: "s1", Caller: view.Identity("caller"), RemotePKID: []byte("pkid")})
	ctx, _ = viewservice.NewContext(context.TODO(), registry, "p", sessionFactory, resolver, idProvider, nil, responderSession, nil, emptyTracer, lic)
	ctx.Dispose()
	// NewContext also registers the default session for its caller; Dispose closes it once.
	require.Equal(t, 1, responderSession.CloseCallCount())
}

func TestContextGetSession(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewServiceProvider()
	idProvider := &mock.IdentityProvider{}
	resolver := &mock.EndpointService{}
	sessionFactory := &mock.SessionFactory{}
	session := &mock.Session{}
	session.InfoReturns(view.SessionInfo{ID: "s1"})

	ctx, _ := viewservice.NewContext(context.TODO(), registry, "p", sessionFactory, resolver, idProvider, nil, nil, nil, emptyTracer, nil)

	dv := &DummyView{}
	// Case: create new session
	party2 := view.Identity("party2")
	resolver.ResolverReturns(&endpoint.Resolver{ID: party2}, []byte("pkid"), nil)
	sessionFactory.NewSessionReturns(session, nil)
	s2, err := ctx.GetSession(dv, party2)
	require.NoError(t, err)
	require.NotNil(t, s2)

	// Case: session already exists (reusing s2)
	s, err := ctx.GetSession(dv, party2)
	require.NoError(t, err)
	require.Equal(t, session, s)

	// Case: session by ID
	// PutSession only puts it under ViewID + PartyID.
	// GetSessionByID expects it under SessionID + PartyID.
	err = ctx.PutSessionByID("sid", party2, session)
	require.NoError(t, err)
	s3, err := ctx.GetSessionByID("sid", party2)
	require.NoError(t, err)
	require.Equal(t, session, s3)

	// Case: a closed session by ID is replaced
	closed := &mock.Session{}
	closed.InfoReturns(view.SessionInfo{ID: "sid", Closed: true})
	require.NoError(t, ctx.PutSessionByID("sid", party2, closed))
	fresh := &mock.Session{}
	sessionFactory.NewSessionWithIDReturns(fresh, nil)
	s4, err := ctx.GetSessionByID("sid", party2)
	require.NoError(t, err)
	require.Same(t, fresh, s4)
	require.Equal(t, 1, sessionFactory.NewSessionWithIDCallCount())
}

// TestGetSessionKeyedByCallerType checks that GetSession keys a session by the caller view's type
// and the party. A child view that passes Initiator() as caller gets the session the initiator
// opened, as the bundled endorsement views do; a child view that passes its own type gets a new
// session; a closed session is replaced.
// namedView is a view whose values have distinct addresses, unlike those of a zero-size type.
type namedView struct{ name string }

func (*namedView) Call(view.Context) (any, error) { return nil, nil }

func TestGetSessionKeyedByCallerType(t *testing.T) {
	t.Parallel()
	bob := view.Identity("bob")
	resolver := &mock.EndpointService{}
	resolver.ResolverReturns(&endpoint.Resolver{ID: bob}, []byte("pkid"), nil)
	sessionFactory := &mock.SessionFactory{}
	negotiation, other, replacement := &mock.Session{}, &mock.Session{}, &mock.Session{}
	sessionFactory.NewSessionReturnsOnCall(0, negotiation, nil)
	sessionFactory.NewSessionReturnsOnCall(1, other, nil)
	sessionFactory.NewSessionReturnsOnCall(2, replacement, nil)

	initiator := &namedView{name: "initiator"}
	ctx, err := viewservice.NewContextForInitiator("c", t.Context(), viewservice.NewServiceProvider(), sessionFactory, resolver, &mock.IdentityProvider{}, nil, initiator, emptyTracer, nil)
	require.NoError(t, err)

	s, err := ctx.GetSession(ctx.Initiator(), bob)
	require.NoError(t, err)
	require.Same(t, negotiation, s)

	child := &mock.View{}
	_, err = ctx.RunView(child, view.WithViewCall(func(childCtx view.Context) (any, error) {
		s, err := childCtx.GetSession(childCtx.Initiator(), bob)
		require.NoError(t, err)
		require.Same(t, negotiation, s, "a child view finds the initiator's session")

		s, err = childCtx.GetSession(&namedView{name: "another"}, bob)
		require.NoError(t, err)
		require.Same(t, negotiation, s, "another value of the initiator's type finds it too")

		s, err = childCtx.GetSession(child, bob)
		require.NoError(t, err)
		require.Same(t, other, s, "a child view as caller gets its own session")
		return nil, nil
	}))
	require.NoError(t, err)

	negotiation.InfoReturns(view.SessionInfo{Closed: true})
	s, err = ctx.GetSession(ctx.Initiator(), bob)
	require.NoError(t, err)
	require.Same(t, replacement, s, "a closed session is replaced")

	require.Equal(t, 3, sessionFactory.NewSessionCallCount())
	for i, caller := range []view.View{initiator, child, initiator} {
		got, _, _, _ := sessionFactory.NewSessionArgsForCall(i)
		require.Equal(t, viewservice.GetIdentifier(caller), got, "session %d names its caller, which picks the responder", i)
	}
}

func TestContextRace(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewServiceProvider()
	idProvider := &mock.IdentityProvider{}
	idProvider.DefaultIdentityReturns([]byte("alice"))
	resolver := &mock.EndpointService{}
	resolver.ResolverReturns(&endpoint.Resolver{ID: []byte("alice")}, nil, nil)
	resolver.GetIdentityReturns([]byte("bob"), nil)
	defaultSession := &mock.Session{}
	session := &mock.Session{}
	session.InfoReturns(view.SessionInfo{
		ID:             "",
		Caller:         nil,
		CallerViewID:   "",
		RemoteEndpoint: "",
		RemotePKID:     nil,
		Closed:         false,
	})
	sessionFactory := &mock.SessionFactory{}
	sessionFactory.NewSessionReturns(session, nil)

	viewCtx, err := viewservice.NewContext(context.TODO(), registry, "pineapple", sessionFactory, resolver, idProvider, []byte("charlie"), defaultSession, []byte("caller"), emptyTracer, nil)
	require.NoError(t, err)

	dv := &DummyView{}
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			_, err := viewCtx.GetSession(dv, []byte("alice"))
			assert.NoError(t, err)
		})
		wg.Go(func() {
			_, err := viewCtx.GetSessionByID(utils.GenerateUUID(), []byte("alice"))
			assert.NoError(t, err)
		})
		wg.Go(func() {
			_, err := viewCtx.GetSessionByID("session id", []byte("alice"))
			assert.NoError(t, err)
		})
		wg.Go(func() {
			viewCtx.StartSpan("span").End()
		})
	}
	wg.Wait()
}

// fanOutView opens a session to its party and fails when told to.
type fanOutView struct {
	party view.Identity
	fail  bool
	onErr func()
}

func (v *fanOutView) Call(viewCtx view.Context) (any, error) {
	if _, err := viewCtx.GetSession(v, v.party); err != nil {
		return nil, err
	}
	viewCtx.OnError(v.onErr)
	if v.fail {
		return nil, errors.New("failed")
	}
	return nil, nil
}

// Views run concurrently on one context, one session each, must not race, must have
// all their sessions disposed with the context, and must run only their own error callbacks.
func TestContextRunViewConcurrently(t *testing.T) {
	t.Parallel()
	resolver := &mock.EndpointService{}
	resolver.ResolverStub = func(_ context.Context, party view.Identity) (*endpoint.Resolver, []byte, error) {
		return &endpoint.Resolver{ID: party}, nil, nil
	}
	var mu sync.Mutex
	var sessions []*mock.Session
	sessionFactory := &mock.SessionFactory{}
	sessionFactory.NewSessionStub = func(string, string, string, []byte) (view.Session, error) {
		mu.Lock()
		defer mu.Unlock()
		s := &mock.Session{}
		sessions = append(sessions, s)
		return s, nil
	}
	viewCtx, err := viewservice.NewContext(context.TODO(), viewservice.NewServiceProvider(), "fan-out", sessionFactory, resolver, &mock.IdentityProvider{}, []byte("me"), nil, nil, emptyTracer, nil)
	require.NoError(t, err)

	const n = 20
	var callbacks [n]atomic.Bool
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, errs[i] = viewCtx.RunView(&fanOutView{
				party: view.Identity(fmt.Sprintf("party-%d", i)),
				fail:  i == 0,
				onErr: func() { callbacks[i].Store(true) },
			})
		})
	}
	wg.Wait()

	for i := range n {
		assert.Equal(t, i == 0, errs[i] != nil, "view %d", i)
		assert.Equal(t, i == 0, callbacks[i].Load(), "callback of view %d", i)
	}
	require.Len(t, sessions, n)
	viewCtx.Dispose()
	for i, s := range sessions {
		assert.Equal(t, 1, s.CloseCallCount(), "session %d", i)
	}
}

// EndpointService is an interface, so an implementation may return a nil
// resolver together with a nil error. GetSession must report that instead of
// dereferencing it: it consults resolve while looking for an existing session
// and newSession when opening a new one, and both call sites now guard.
func TestContextNilResolver(t *testing.T) {
	t.Parallel()
	registry := viewservice.NewServiceProvider()
	idProvider := &mock.IdentityProvider{}
	resolver := &mock.EndpointService{}
	sessionFactory := &mock.SessionFactory{}
	resolver.ResolverReturns(nil, []byte("pkid"), nil)

	ctx, err := viewservice.NewContext(context.TODO(), registry, "p", sessionFactory, resolver, idProvider, nil, nil, nil, emptyTracer, nil)
	require.NoError(t, err)

	s, err := ctx.GetSession(&DummyView{}, view.Identity("party2"))
	require.Error(t, err)
	require.ErrorContains(t, err, "no endpoint resolver found")
	require.Nil(t, s)
	require.Equal(t, 0, sessionFactory.NewSessionCallCount())

	// GetSessionByID reaches newSessionByID, which must fail the same way: a nil
	// resolver leaves both the endpoint address and pkid empty, so the session
	// could never reach the party.
	s, err = ctx.GetSessionByID("sid", view.Identity("party2"))
	require.Error(t, err)
	require.ErrorContains(t, err, "no endpoint resolver found")
	require.Nil(t, s)
	require.Equal(t, 0, sessionFactory.NewSessionWithIDCallCount())
}
