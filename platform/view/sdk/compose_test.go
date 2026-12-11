/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

type configService struct{ driver.ConfigService }

// newRegistry returns a registry holding a configuration, as a node's registry does.
func newRegistry(t *testing.T) *internalview.ServiceProvider {
	t.Helper()
	r := internalview.NewServiceProvider()
	require.NoError(t, r.RegisterService(&configService{}))
	return r
}

// installer is a module that implements only Install.
type installer struct {
	name string
	log  *[]string
}

func (m *installer) Install(*dig.Container, driver.ConfigService) error {
	*m.log = append(*m.log, m.name+".Install")
	return nil
}

// initializer is a module that implements Install and Init.
type initializer struct{ installer }

func (m *initializer) Init(ctx context.Context, _ *dig.Container) error {
	if ctx.Value(callerCtxKey{}) == nil {
		return errors.New("Init did not get the caller's context")
	}
	*m.log = append(*m.log, m.name+".Init")
	return nil
}

// fullModule is a module that implements every phase; it returns err from the phase failIn.
type fullModule struct {
	initializer
	failIn string
	err    error
}

func (m *fullModule) record(phase string) error {
	*m.log = append(*m.log, m.name+"."+phase)
	if phase == m.failIn {
		return m.err
	}
	return nil
}

func (m *fullModule) Start(context.Context, *dig.Container) error     { return m.record("Start") }
func (m *fullModule) PostStart(context.Context, *dig.Container) error { return m.record("PostStart") }

func (m *fullModule) Stop(ctx context.Context) error {
	if ctx.Value(callerCtxKey{}) == nil {
		return errors.New("Stop did not get the caller's context")
	}
	return m.record("Stop")
}

// callerCtxKey marks the context the tests pass to Install and Stop, so that each module can
// check that Init and Stop get it.
type callerCtxKey struct{}

func callerCtx(t *testing.T) context.Context {
	t.Helper()
	return context.WithValue(t.Context(), callerCtxKey{}, true)
}

var (
	_ driver.Initializer = (*fullModule)(nil)
	_ driver.Starter     = (*fullModule)(nil)
	_ driver.PostStarter = (*fullModule)(nil)
	_ driver.Stopper     = (*fullModule)(nil)
)

func newFull(name string, log *[]string) *fullModule {
	return &fullModule{initializer: initializer{installer{name: name, log: log}}}
}

func runAll(t *testing.T, s driver.SDK) {
	t.Helper()
	require.NoError(t, s.Install(callerCtx(t)))
	require.NoError(t, s.Start(t.Context()))
	require.NoError(t, s.PostStart(t.Context()))
	require.NoError(t, s.Stop(callerCtx(t)))
}

// Compose and the equivalent chain of Wrap run every phase in the same order: every Install
// before any Init, Init and PostStart bottom-up, Start and Stop top-down. A module is skipped
// in the phases it does not implement.
func TestWrapAndComposeRunPhasesInOrder(t *testing.T) {
	t.Parallel()
	want := []string{
		"c.Install", "b.Install", "a.Install", "a.Init", "b.Init", "c.Init",
		"c.Start", "a.Start", "a.PostStart", "c.PostStart", "c.Stop", "a.Stop",
	}

	var flat []string
	runAll(t, sdk.Compose(newRegistry(t),
		newFull("a", &flat), &initializer{installer{"b", &flat}}, newFull("c", &flat)))
	require.Equal(t, want, flat)

	var chained []string
	base := sdk.NewBase(dig.New(), newRegistry(t))
	runAll(t, sdk.Wrap(sdk.Wrap(sdk.Wrap(base,
		newFull("a", &chained)), &initializer{installer{"b", &chained}}), newFull("c", &chained)))
	require.Equal(t, want, chained)
}

func TestWrapStopsAtFirstError(t *testing.T) {
	t.Parallel()
	var log []string
	b := newFull("b", &log)
	b.failIn, b.err = "Start", errors.New("b failed")
	s := sdk.Compose(newRegistry(t), newFull("a", &log), b)

	require.NoError(t, s.Install(callerCtx(t)))
	require.ErrorIs(t, s.Start(t.Context()), b.err)
	require.NotContains(t, log, "a.Start")
}

func TestWrapStopJoinsErrors(t *testing.T) {
	t.Parallel()
	var log []string
	a, b, c := newFull("a", &log), newFull("b", &log), newFull("c", &log)
	a.failIn, a.err = "Stop", errors.New("a failed")
	c.failIn, c.err = "Stop", errors.New("c failed")

	err := sdk.Compose(newRegistry(t), a, b, c).Stop(callerCtx(t))
	require.ErrorIs(t, err, a.err)
	require.ErrorIs(t, err, c.err)
	require.Equal(t, []string{"c.Stop", "b.Stop", "a.Stop"}, log)
}

// The base takes its configuration from the registry, whatever its type, and provides the
// registry into the container.
func TestNewBase(t *testing.T) {
	t.Parallel()
	r := newRegistry(t)
	c := dig.New()
	s := sdk.NewBase(c, r)

	require.Same(t, c, s.Container())
	cfg, err := r.GetService(new(driver.ConfigService))
	require.NoError(t, err)
	require.Same(t, cfg, s.ConfigService())
	require.NoError(t, c.Invoke(func(got driver.Registry) { require.Same(t, r, got) }))
}
