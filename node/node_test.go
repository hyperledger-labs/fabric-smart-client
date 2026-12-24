/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package node

import (
	"context"
	"io"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// mockSDK is a minimal driver.SDK for testing; PostStart and Stop do nothing.
type mockSDK struct {
	installErr error
	startErr   error
	installed  bool
	started    bool
}

func (m *mockSDK) Install(context.Context) error {
	if m.installErr != nil {
		return m.installErr
	}
	m.installed = true
	return nil
}

func (m *mockSDK) Start(_ context.Context) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.started = true
	return nil
}

func (*mockSDK) PostStart(context.Context) error     { return nil }
func (*mockSDK) Stop(context.Context) error          { return nil }
func (*mockSDK) Container() *dig.Container           { return nil }
func (*mockSDK) ConfigService() driver.ConfigService { return nil }

// mockSDKWithPostStart additionally implements PostStart.
type mockSDKWithPostStart struct {
	mockSDK
	postStartErr error
	postStarted  bool
}

func (m *mockSDKWithPostStart) PostStart(_ context.Context) error {
	if m.postStartErr != nil {
		return m.postStartErr
	}
	m.postStarted = true
	return nil
}

// panicSDK panics during Install to test panic recovery.
type panicSDK struct{ mockSDK }

func (*panicSDK) Install(context.Context) error { panic("test panic") }

func newTestNode() *Node {
	return &Node{
		sdks:     []driver.SDK{},
		registry: sdk.NewServiceRegistry(),
		id:       "test-node",
	}
}

// storeOpenerSDK registers a StoreOpener on Install that records the
// configured skipCreateTable of persistence "mydb" when it is called.
type storeOpenerSDK struct {
	mockSDK
	n       *Node
	skipped []bool
	err     error
	panic   bool
}

func (s *storeOpenerSDK) Install(context.Context) error {
	return s.n.RegisterService(storeOpenerFunc(func(context.Context) error {
		if s.panic {
			panic("open stores")
		}
		var opts struct{ SkipCreateTable bool }
		if err := s.n.config.(*config.Service).UnmarshalKey("fsc.persistences.mydb.opts", &opts); err != nil {
			return err
		}
		s.skipped = append(s.skipped, opts.SkipCreateTable)
		return s.err
	}))
}

type storeOpenerFunc func(context.Context) error

func (f storeOpenerFunc) OpenStores(ctx context.Context) error { return f(ctx) }

// Migrate installs every SDK without starting it and calls the registered
// StoreOpener with skipCreateTable forced to whether the options only check; the
// opener's error is returned.
func TestNode_Migrate(t *testing.T) {
	t.Parallel()

	for _, opts := range [][]migrate.Option{nil, {migrate.WithCheckOnly()}, {migrate.WithSQLOutput(io.Discard)}} {
		n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
		require.NoError(t, err)
		sdk := &storeOpenerSDK{n: n}
		require.NoError(t, n.InstallSDK(sdk))
		require.NoError(t, n.Migrate(t.Context(), opts...))
		require.Equal(t, []bool{opts != nil}, sdk.skipped)
		require.False(t, sdk.started)
	}

	n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	require.NoError(t, n.InstallSDK(&storeOpenerSDK{n: n, err: errors.New("pending")}))
	require.ErrorContains(t, n.Migrate(t.Context(), migrate.WithCheckOnly()), "pending")
}

// An SDK that fails Install after registering the StoreOpener does not hide the
// other stores: Migrate still opens them and joins both errors.
func TestNode_Migrate_InstallFails(t *testing.T) {
	t.Parallel()
	n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	installErr, openErr := errors.New("kvs pending"), errors.New("vault pending")
	require.NoError(t, n.InstallSDK(&failingInstallSDK{storeOpenerSDK{n: n, err: openErr}, installErr}))
	err = n.Migrate(t.Context(), migrate.WithCheckOnly())
	require.ErrorIs(t, err, installErr)
	require.ErrorIs(t, err, openErr)
}

type failingInstallSDK struct {
	storeOpenerSDK
	err error
}

func (s *failingInstallSDK) Install(ctx context.Context) error {
	if err := s.storeOpenerSDK.Install(ctx); err != nil {
		return err
	}
	return s.err
}

// A panic in an SDK's Install or in the StoreOpener fails Migrate with an error
// instead of crashing the process.
func TestNode_Migrate_PanicRecovery(t *testing.T) {
	t.Parallel()
	n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	require.NoError(t, n.InstallSDK(&panicSDK{}))
	require.ErrorContains(t, n.Migrate(t.Context()), "migrate triggered panic: test panic")

	n, err = New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	require.NoError(t, n.InstallSDK(&storeOpenerSDK{n: n, panic: true}))
	require.ErrorContains(t, n.Migrate(t.Context()), "migrate triggered panic: open stores")

	// A check-only run keeps the install error next to the opener's panic.
	n, err = New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	installErr := errors.New("kvs pending")
	require.NoError(t, n.InstallSDK(&failingInstallSDK{storeOpenerSDK{n: n, panic: true}, installErr}))
	err = n.Migrate(t.Context(), migrate.WithCheckOnly())
	require.ErrorIs(t, err, installErr)
	require.ErrorContains(t, err, "migrate triggered panic: open stores")
}

func TestNode_Migrate_NoStoreOpener(t *testing.T) {
	t.Parallel()
	n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	require.ErrorContains(t, n.Migrate(t.Context()), "no store opener registered")
}

func TestNode_ID(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.Equal(t, "test-node", n.ID())
}

func TestNode_InstallSDK(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDK{}))
	require.Len(t, n.sdks, 1)
}

func TestNode_InstallSDK_Multiple(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDK{}))
	require.NoError(t, n.InstallSDK(&mockSDK{}))
	require.Len(t, n.sdks, 2)
}

func TestNode_Start_Success(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	sdk := &mockSDK{}
	require.NoError(t, n.InstallSDK(sdk))
	require.NoError(t, n.Start(t.Context()))
	require.True(t, sdk.installed)
	require.True(t, sdk.started)
}

func TestNode_Start_NoSDKs(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.Start(t.Context()))
}

func TestNode_Start_InstallError(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDK{installErr: errors.New("install failed")}))
	require.Error(t, n.Start(t.Context()))
	require.False(t, n.installed)
}

func TestNode_Start_StartError(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDK{startErr: errors.New("start failed")}))
	require.Error(t, n.Start(t.Context()))
}

func TestNode_Start_PostStart(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	sdk := &mockSDKWithPostStart{}
	require.NoError(t, n.InstallSDK(sdk))
	require.NoError(t, n.Start(t.Context()))
	require.True(t, sdk.postStarted)
}

func TestNode_Start_PostStartError(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDKWithPostStart{postStartErr: errors.New("post-start failed")}))
	require.Error(t, n.Start(t.Context()))
}

func TestNode_Start_PanicRecovery(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&panicSDK{}))
	err := n.Start(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "install triggered panic")
}

func TestNode_Stop(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.Start(t.Context()))
	require.NotPanics(t, func() { _ = n.Stop(t.Context()) })
}

func TestNode_Stop_BeforeStart(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	// Stop without Start must not panic (cancel is nil)
	require.NotPanics(t, func() { _ = n.Stop(t.Context()) })
}

func TestNode_InstallSDK_BeforeInstall(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.InstallSDK(&mockSDK{}))
	require.Len(t, n.sdks, 1)
}

func TestNode_InstallSDK_AfterInstall(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	require.NoError(t, n.Install(t.Context()))
	err := n.InstallSDK(&mockSDK{})
	require.Error(t, err)
}

func TestNode_RegisterAndGetService(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	svc := &mockSDK{}
	require.NoError(t, n.RegisterService(svc))
	got, err := n.GetService((*mockSDK)(nil))
	require.NoError(t, err)
	require.Equal(t, svc, got)
}

func TestNode_GetService_NotFound(t *testing.T) {
	t.Parallel()
	n := newTestNode()
	_, err := n.GetService((*mockSDK)(nil))
	require.Error(t, err)
}

func TestNew(t *testing.T) {
	t.Parallel()

	n, err := New(filepath.Join("..", "platform", "view", "services", "config", "testdata"))
	require.NoError(t, err)
	require.NotNil(t, n)
}

// A missing configuration file gives a node on an empty configuration whose Config, Start and
// Migrate return the error, so commands that need no configuration still run.
func TestNew_NotFound(t *testing.T) {
	t.Parallel()

	n, err := New("./does-not-exist")
	require.NoError(t, err)
	_, err = n.Config()
	require.ErrorIs(t, err, config.ErrConfigFileNotFound)
	require.ErrorIs(t, n.Start(t.Context()), config.ErrConfigFileNotFound)
}
