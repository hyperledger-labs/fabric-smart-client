/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"

	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	iviewservicemock "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/disabled"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func TestMain(m *testing.M) {
	if err := logging.Init(logging.Config{LogSpec: "debug"}); err != nil {
		panic(err)
	}
	m.Run()
}

func TestManager(t *testing.T) {
	t.Parallel()
	sp := &viewmock.ServiceProvider{}
	sf := &iviewservicemock.SessionFactory{}
	es := &iviewservicemock.EndpointService{}
	ip := &iviewservicemock.IdentityProvider{}
	registry := viewservice.NewRegistry()
	tp := noop.NewTracerProvider()
	mp := &disabled.Provider{}
	lic := &iviewservicemock.LocalIdentityChecker{}

	metrics := iviewservice.NewMetrics(mp)
	cf := iviewservice.NewContextFactory(sp, sf, es, ip, tp, metrics, lic)
	manager := iviewservice.NewManager(ip, registry, metrics, cf, iviewservice.NewDefaultRunner())
	require.NotNil(t, manager)

	// Test Me
	ip.DefaultIdentityReturns(view.Identity("me"))
	require.Equal(t, view.Identity("me"), ip.DefaultIdentity())

	factory := &viewmock.Factory{}
	err := registry.RegisterFactory("v1", factory)
	require.NoError(t, err)

	v := &viewmock.View{}
	factory.NewViewReturns(v, nil)
	v2, err := manager.NewView("v1", nil)
	require.NoError(t, err)
	require.Equal(t, v, v2)

	// Test InitiateView
	ctx := context.Background()
	ip.DefaultIdentityReturns(view.Identity("me"))
	v.CallReturns("result", nil)

	res, err := manager.InitiateView(ctx, v)
	require.NoError(t, err)
	require.Equal(t, "result", res)

	// Test Ctx
	contexts, err := manager.InitiateContext(ctx, v)
	require.NoError(t, err)
	require.NotNil(t, contexts)

	ctxRetrieved, err := manager.Context(contexts.ID())
	require.NoError(t, err)
	require.Equal(t, contexts, ctxRetrieved)

	// Test DeleteContext
	manager.DeleteContext(contexts.ID())
	_, err = manager.Context(contexts.ID())
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found")

	// Test InitiateViewWithIdentity
	res, err = manager.InitiateViewWithIdentity(ctx, v, view.Identity("alice"))
	require.NoError(t, err)
	require.Equal(t, "result", res)

	var nilCtx context.Context
	res, err = manager.InitiateViewWithIdentity(nilCtx, v, view.Identity("alice"))
	require.Error(t, err)
	require.Nil(t, res)
	require.Contains(t, err.Error(), "context is nil")

	// Test InitiateContextWithIdentity
	c2, err := manager.InitiateContextWithIdentity(ctx, v, view.Identity("alice"))
	require.NoError(t, err)
	require.NotNil(t, c2)

	// Test InitiateContextWithIdentityAndID
	c3, err := manager.InitiateContextWithIdentityAndID(ctx, v, view.Identity("alice"), "cid3")
	require.NoError(t, err)
	require.Equal(t, "cid3", c3.ID())

	// Test GetManager
	sp.GetServiceReturns(manager, nil)
	m2, err := viewservice.GetManager(sp)
	require.NoError(t, err)
	require.Equal(t, manager, m2)

	// Test Initiate
	mockCtx := &viewmock.Context{}
	mockCtx.ContextReturns(context.Background())
	mockCtx.GetServiceReturns(manager, nil)
	res, err = viewservice.Initiate(mockCtx, v)
	require.NoError(t, err)
	require.Equal(t, "result", res)

	// Test Manager.Initiate
	err = registry.RegisterResponder(v, "") // Register as initiator
	require.NoError(t, err)
	res, err = manager.Initiate(context.Background(), view.GetIdentifier(v))
	require.NoError(t, err)
	require.Equal(t, "result", res)
}

// newResponderManager returns a Manager backed by a real context factory, and the session
// factory its contexts delete sessions with.
func newResponderManager() (*iviewservice.Manager, *iviewservicemock.SessionFactory) {
	sf := &iviewservicemock.SessionFactory{}
	ip := &iviewservicemock.IdentityProvider{}
	ip.DefaultIdentityReturns(view.Identity("me"))
	registry := viewservice.NewRegistry()
	metrics := iviewservice.NewMetrics(&disabled.Provider{})
	cf := iviewservice.NewContextFactory(&viewmock.ServiceProvider{}, sf, &iviewservicemock.EndpointService{}, ip, noop.NewTracerProvider(), metrics, &iviewservicemock.LocalIdentityChecker{})
	return iviewservice.NewManager(ip, registry, metrics, cf, iviewservice.NewDefaultRunner()), sf
}

func newSession(id, caller, pkid string) *viewmock.Session {
	s := &viewmock.Session{}
	s.InfoReturns(view.SessionInfo{ID: id, Caller: view.Identity(caller), RemotePKID: []byte(pkid)})
	return s
}

// closedSessions returns the given sessions that were closed, as "id@pkid".
func closedSessions(sessions ...*viewmock.Session) map[string]bool {
	closed := map[string]bool{}
	for _, s := range sessions {
		if s.CloseCallCount() > 0 {
			info := s.Info()
			closed[info.ID+"@"+string(info.RemotePKID)] = true
		}
	}
	return closed
}

func TestNewSessionContext(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()

	// Case 1: New context
	session := newSession("s1", "alice", "")
	ctx, _, err := manager.NewResponderContext(t.Context(), "c1", session, view.Identity("alice"), nil)
	require.NoError(t, err)
	require.NotNil(t, ctx)
	registered, err := manager.Context("c1")
	require.NoError(t, err)
	require.Same(t, session, registered.Session())

	// Case 2: Reuse context, the same session joins without replacing the registered context
	ctx2, _, err := manager.NewResponderContext(t.Context(), "c1", session, view.Identity("alice"), nil)
	require.NoError(t, err)
	require.Same(t, session, ctx2.Session())
	again, err := manager.Context("c1")
	require.NoError(t, err)
	require.Same(t, registered, again)

	// Case 3: Update session in existing context
	session2 := newSession("s2", "bob", "")
	ctx3, _, err := manager.NewResponderContext(t.Context(), "c1", session2, view.Identity("bob"), nil)
	require.NoError(t, err)
	require.Same(t, session2, ctx3.Session())
	registered, err = manager.Context("c1")
	require.NoError(t, err)
	require.Same(t, session2, registered.Session())

	// Case 4: the same session ID from another party is a different session
	session3 := newSession("s2", "carol", "pkid-carol")
	ctx4, _, err := manager.NewResponderContext(t.Context(), "c1", session3, view.Identity("carol"), nil)
	require.NoError(t, err)
	require.Same(t, session3, ctx4.Session())
}

// TestNewResponderContextRejectsInitiatorContext checks that an incoming session naming the ID
// of a context this node initiated does not get that context. The ID travels on every message
// of the protocol, so any counterparty can name it.
func TestNewResponderContextRejectsInitiatorContext(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()

	initiatorCtx, err := manager.InitiateContext(t.Context(), &viewmock.View{})
	require.NoError(t, err)

	responderCtx, release, err := manager.NewResponderContext(t.Context(), initiatorCtx.ID(), newSession("s1", "bob", "pkid-bob"), view.Identity("me"), view.Identity("bob"))
	require.ErrorIs(t, err, iviewservice.ErrNotResponderContext)
	require.Nil(t, responderCtx)
	require.Nil(t, release)

	// The initiator context is still registered, untouched.
	c, err := manager.Context(initiatorCtx.ID())
	require.NoError(t, err)
	require.Same(t, initiatorCtx, c)
	require.Nil(t, c.Session())
}

// TestNewResponderContextAttachedSessionsAreDisposed checks that every session attached to a
// responder context, including several from the same party, is closed when the context is deleted.
func TestNewResponderContextAttachedSessionsAreDisposed(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()

	// The same party attaches several times, also with one session ID from two of its PKIDs.
	sessions := []*viewmock.Session{
		newSession("s1", "bob", "pkid-bob-1"),
		newSession("s2", "bob", "pkid-bob-1"),
		newSession("s3", "bob", "pkid-bob-1"),
		newSession("s3", "bob", "pkid-bob-2"),
	}
	for _, s := range sessions {
		_, _, err := manager.NewResponderContext(t.Context(), "c1", s, view.Identity("me"), view.Identity("bob"))
		require.NoError(t, err)
	}

	manager.DeleteContext("c1")
	require.Equal(t, map[string]bool{"s1@pkid-bob-1": true, "s2@pkid-bob-1": true, "s3@pkid-bob-1": true, "s3@pkid-bob-2": true}, closedSessions(sessions...))
}

// TestNewResponderContextAttachKeepsDefaultSession checks that the peer-chosen ID of an attaching
// session cannot replace the default session, which responders reach with GetSession(nil, party).
func TestNewResponderContextAttachKeepsDefaultSession(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()
	bob := view.Identity("bob")

	s1 := newSession("s1", "bob", "pkid-bob")
	ctx, _, err := manager.NewResponderContext(t.Context(), "c1", s1, view.Identity("me"), bob)
	require.NoError(t, err)

	_, _, err = manager.NewResponderContext(t.Context(), "c1", newSession("", "bob", "pkid-bob"), view.Identity("me"), bob)
	require.ErrorIs(t, err, iviewservice.ErrInvalidSessionID)

	_, _, err = manager.NewResponderContext(t.Context(), "c1", newSession("s2", "bob", "pkid-bob"), view.Identity("me"), bob)
	require.NoError(t, err)

	s, err := ctx.GetSession(nil, bob)
	require.NoError(t, err)
	require.Same(t, s1, s)
}

// TestNewResponderContextLastReleaseDisposes checks that a responder context, shared by the
// responder that created it and one that attached later, is disposed only when the last of
// them releases it, whichever returns first.
func TestNewResponderContextLastReleaseDisposes(t *testing.T) {
	t.Parallel()
	for _, creatorFirst := range []bool{true, false} {
		manager, _ := newResponderManager()
		s1, s2 := newSession("s1", "bob", "pkid-bob"), newSession("s2", "bob", "pkid-bob")
		creatorCtx, cancelCreator := context.WithCancel(t.Context())
		creator, releaseCreator, err := manager.NewResponderContext(creatorCtx, "c1", s1, view.Identity("me"), view.Identity("bob"))
		require.NoError(t, err)
		attached, releaseAttached, err := manager.NewResponderContext(t.Context(), "c1", s2, view.Identity("me"), view.Identity("bob"))
		require.NoError(t, err)

		first, last := releaseCreator, releaseAttached
		if !creatorFirst {
			first, last = releaseAttached, releaseCreator
		}
		first()
		first() // a second call is a no-op
		if creatorFirst {
			// respond cancels the creator's go context when the creator returns.
			cancelCreator()
			require.Error(t, creator.Context().Err(), "each responder runs on its own go context")
			require.NoError(t, attached.Context().Err(), "the attached responder keeps its own go context")
		}
		require.Empty(t, closedSessions(s1, s2), "no session is closed while a responder runs")
		c, err := manager.Context("c1")
		require.NoError(t, err)
		require.NoError(t, c.Context().Err(), "the shared go context outlives each responder's")

		last()
		require.Equal(t, map[string]bool{"s1@pkid-bob": true, "s2@pkid-bob": true}, closedSessions(s1, s2))
		require.Error(t, c.Context().Err(), "the shared go context is cancelled at the last release")
		_, err = manager.Context("c1")
		require.ErrorIs(t, err, iviewservice.ErrContextNotFound)
		cancelCreator()
	}
}

// TestNewResponderContextReleasedWhenCtxDone checks that a responder whose go context is done
// releases its context.
func TestNewResponderContextReleasedWhenCtxDone(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()

	s1 := newSession("s1", "bob", "pkid-bob")
	ctx, cancel := context.WithCancel(t.Context())
	_, _, err := manager.NewResponderContext(ctx, "c1", s1, view.Identity("me"), view.Identity("bob"))
	require.NoError(t, err)
	cancel()
	require.Eventually(t, func() bool {
		_, err := manager.Context("c1")
		return errors.Is(err, iviewservice.ErrContextNotFound)
	}, time.Second, time.Millisecond)
	require.Equal(t, map[string]bool{"s1@pkid-bob": true}, closedSessions(s1))
}

// TestNewResponderContextReleaseAfterDelete checks that releasing a context that DeleteContext
// removed neither disposes it again nor touches a newer context with the same ID.
func TestNewResponderContextReleaseAfterDelete(t *testing.T) {
	t.Parallel()
	manager, _ := newResponderManager()

	s1, s2 := newSession("s1", "bob", "pkid-bob"), newSession("s2", "bob", "pkid-bob")
	_, release, err := manager.NewResponderContext(t.Context(), "c1", s1, view.Identity("me"), view.Identity("bob"))
	require.NoError(t, err)
	manager.DeleteContext("c1")
	closes := s1.CloseCallCount()

	_, _, err = manager.NewResponderContext(t.Context(), "c1", s2, view.Identity("me"), view.Identity("bob"))
	require.NoError(t, err)
	release()
	c, err := manager.Context("c1")
	require.NoError(t, err)
	require.Equal(t, "s2", c.Session().Info().ID)
	require.Equal(t, closes, s1.CloseCallCount())
	require.Zero(t, s2.CloseCallCount())
}
