/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// package cli (internal) to access unexported serve and startCmd functions.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

// fakeNode records the lifecycle calls the commands make, in order, on events.
type fakeNode struct {
	installErr, startErr, migrateErr, cfgErr error
	cfg                                      driver.ConfigService
	events                                   chan string
	// install, if set, runs in Install with Install's context.
	install func(ctx context.Context)
	// stop, if set, runs in Stop with Stop's context.
	stop      func(ctx context.Context)
	checkOnly []bool
	opts      [][]migrate.Option
}

func newFakeNode() *fakeNode { return &fakeNode{events: make(chan string, 16)} }

func (n *fakeNode) ID() string { n.events <- "id"; return "test-id" }
func (n *fakeNode) Install(ctx context.Context) error {
	n.events <- "install"
	if n.install != nil {
		n.install(ctx)
	}
	return n.installErr
}
func (n *fakeNode) Start(context.Context) error           { n.events <- "start"; return n.startErr }
func (n *fakeNode) Config() (driver.ConfigService, error) { return n.cfg, n.cfgErr }
func (n *fakeNode) Stop(ctx context.Context) error {
	n.events <- "stop"
	if n.stop != nil {
		n.stop(ctx)
	}
	return nil
}

func (n *fakeNode) Migrate(_ context.Context, opts ...migrate.Option) error {
	n.checkOnly = append(n.checkOnly, migrate.CheckOnly(opts...))
	n.opts = append(n.opts, opts)
	return n.migrateErr
}

// drain returns the events recorded so far.
func (n *fakeNode) drain() []string {
	var got []string
	for {
		select {
		case e := <-n.events:
			got = append(got, e)
		default:
			return got
		}
	}
}

// waitThenSignal sends SIGTERM to the process once the node logged that it started.
func waitThenSignal(t *testing.T, n *fakeNode) {
	t.Helper()
	go func() {
		for e := range n.events {
			if e == "id" {
				_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
				return
			}
		}
	}()
}

func TestNodeCmd(t *testing.T) {
	t.Parallel()
	var names []string
	for _, sub := range nodeCmd(newFakeNode(), nil).Commands() {
		names = append(names, sub.Name())
	}
	require.ElementsMatch(t, []string{"start", "migrate", "peers"}, names)
}

func TestStartCmd_TrailingArgs(t *testing.T) {
	t.Parallel()
	cmd := startCmd(newFakeNode(), nil)
	err := cmd.RunE(cmd, []string{"unexpected"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "trailing args detected")
}

// setup runs after Install and before Start, so views it registers exist before the node
// serves; the ready line comes after Start.
func TestServe_SetupBeforeStart(t *testing.T) { //nolint:paralleltest // signals the process
	n := newFakeNode()
	setup := func() error { n.events <- "setup"; return nil }
	done := make(chan []string)
	go func() {
		var events []string
		for e := range n.events {
			events = append(events, e)
			if e == "id" {
				_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
			}
			if e == "stop" {
				done <- events
				return
			}
		}
	}()
	require.NoError(t, serve(t.Context(), n, setup))
	require.Equal(t, []string{"install", "setup", "start", "id", "stop"}, <-done)
}

// A failing setup fails the command without starting the node, and stops what Install built.
func TestServe_SetupError(t *testing.T) {
	t.Parallel()
	n := newFakeNode()
	err := serve(t.Context(), n, func() error { return errors.New("boom") })
	require.EqualError(t, err, "boom")
	require.Equal(t, []string{"install", "stop"}, n.drain())
}

func TestServe_InstallError(t *testing.T) {
	t.Parallel()
	n := newFakeNode()
	n.installErr = errors.New("install failed")
	called := false
	require.ErrorContains(t, serve(t.Context(), n, func() error { called = true; return nil }), "install failed")
	require.False(t, called)
	require.Equal(t, []string{"install", "stop"}, n.drain())
}

func TestServe_StartError(t *testing.T) {
	t.Parallel()
	n := newFakeNode()
	n.startErr = errors.New("start failed")
	require.ErrorContains(t, serve(t.Context(), n, nil), "start failed")
	require.Equal(t, []string{"install", "start", "stop"}, n.drain())
}

func TestServe_InvalidProfilerEnv(t *testing.T) { //nolint:paralleltest
	t.Setenv("FSCNODE_PROFILER", "not-a-bool")
	n := newFakeNode()
	n.startErr = errors.New("stop early")
	require.Error(t, serve(t.Context(), n, nil))
}

func TestServe_ProfilerEnabled(t *testing.T) { //nolint:paralleltest
	t.Setenv("FSCNODE_PROFILER", "true")
	t.Setenv("FSCNODE_CFG_PATH", t.TempDir())
	n := newFakeNode()
	n.startErr = errors.New("stop after profiler")
	require.Error(t, serve(t.Context(), n, nil))
}

// A config path that is a regular file makes the profiler's MkdirAll fail, so
// serve() bails out on profiler.Start() before ever reaching n.Install(t.Context()).
func TestServe_ProfilerStartError(t *testing.T) { //nolint:paralleltest
	file := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	t.Setenv("FSCNODE_PROFILER", "true")
	t.Setenv("FSCNODE_CFG_PATH", file)

	n := newFakeNode()
	require.ErrorContains(t, serve(t.Context(), n, nil), "failed to create profile directory")
	require.Empty(t, n.drain())
}

func TestServe_HappyPath(t *testing.T) { //nolint:paralleltest // signals the process
	n := newFakeNode()
	waitThenSignal(t, n)
	require.NoError(t, serve(t.Context(), n, nil))
}

// A second signal while Stop still runs cancels Stop's context, which ends its waits.
func TestServe_SecondSignalCancelsStop(t *testing.T) { //nolint:paralleltest // signals the process
	n := newFakeNode()
	var calls atomic.Int32
	n.stop = func(ctx context.Context) {
		calls.Add(1)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		<-ctx.Done() // Stop waits until the second signal arrives
	}
	waitThenSignal(t, n)
	require.NoError(t, serve(t.Context(), n, nil))
	require.Equal(t, int32(1), calls.Load())
}

const blockedInstallEnv = "FSC_TEST_BLOCKED_INSTALL"

// TestServeBlockedInstall runs serve with an Install that waits until its context ends, as a
// store waiting for the migration lock does; it runs only as the child process of
// TestServe_SignalDuringInstall.
func TestServeBlockedInstall(t *testing.T) { //nolint:paralleltest // the child process
	if os.Getenv(blockedInstallEnv) == "" {
		t.Skip("runs as the child process of TestServe_SignalDuringInstall")
	}
	n := newFakeNode()
	n.install = func(ctx context.Context) {
		fmt.Println("installing")
		<-ctx.Done()
	}
	_ = serve(context.Background(), n, nil)
}

// A signal while the node still installs ends the process.
func TestServe_SignalDuringInstall(t *testing.T) {
	t.Parallel()
	// On timeout the context kills the child, which fails the test.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestServeBlockedInstall$") //nolint:gosec // re-runs this test binary
	cmd.Env = append(os.Environ(), blockedInstallEnv+"=1")
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	for s := bufio.NewScanner(out); s.Scan() && s.Text() != "installing"; {
	}
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	_, _ = io.Copy(io.Discard, out) // Wait only after the last read

	var exitErr *exec.ExitError
	require.ErrorAs(t, cmd.Wait(), &exitErr)
	require.Equal(t, syscall.SIGTERM, exitErr.Sys().(syscall.WaitStatus).Signal(), "the node ignored SIGTERM while it installed")
}

// --check, --sql, --contract and --forget-opener become migrate options; --check and --sql only check.
func TestMigrateCmd(t *testing.T) {
	t.Parallel()
	n := newFakeNode()
	for _, args := range [][]string{{"migrate"}, {"migrate", "--check"}, {"migrate", "--contract", "--forget-opener", "a", "--forget-opener", "b"}, {"migrate", "--sql"}, {"migrate", "--sql", "--contract"}} {
		cmd := nodeCmd(n, nil) // cobra keeps flag values between runs
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
	}
	require.Equal(t, []bool{false, true, false, true, true}, n.checkOnly)
	require.Equal(t, []int{0, 1, 2, 1, 2}, []int{len(n.opts[0]), len(n.opts[1]), len(n.opts[2]), len(n.opts[3]), len(n.opts[4])})
}

// Each outcome of Migrate gives its exit code; a joined error, one per store,
// takes the most severe code.
func TestMigrateCmdExitCodes(t *testing.T) {
	t.Parallel()

	pending := errors.Join(fmt.Errorf("store [a]: %w", migrate.ErrPending), fmt.Errorf("store [b]: %w", migrate.ErrPending))
	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"pending":              {pending, ExitPending},
		"too new":              {fmt.Errorf("store [a]: %w", migrate.ErrSchemaTooNew), ExitSchemaTooNew},
		"older opener":         {fmt.Errorf("store [a]: %w", migrate.ErrOlderOpener), ExitOlderOpener},
		"older and too new":    {errors.Join(migrate.ErrOlderOpener, migrate.ErrSchemaTooNew), ExitSchemaTooNew},
		"older and pending":    {errors.Join(pending, migrate.ErrOlderOpener), ExitOlderOpener},
		"unreachable":          {errors.New("database [h:5432/db] not reachable"), ExitFailed},
		"pending and too new":  {errors.Join(pending, migrate.ErrSchemaTooNew), ExitSchemaTooNew},
		"pending and failed":   {errors.Join(migrate.ErrPending, errors.New("lock")), ExitFailed},
		"wrapped joined error": {fmt.Errorf("open: %w", pending), ExitPending},
		"go step":              {fmt.Errorf("store [a]: %w", migrate.ErrGoStep), ExitGoStep},
		"go step and pending":  {errors.Join(pending, fmt.Errorf("store [c]: %w", migrate.ErrGoStep)), ExitGoStep},
		"go step and older":    {errors.Join(migrate.ErrGoStep, migrate.ErrOlderOpener), ExitOlderOpener},
		"go step and failed":   {errors.Join(migrate.ErrGoStep, errors.New("lock")), ExitFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newFakeNode()
			n.migrateErr = tc.err
			cmd := nodeCmd(n, nil)
			cmd.SetArgs([]string{"migrate", "--check"})
			var e *ExitError
			require.ErrorAs(t, cmd.Execute(), &e)
			require.Equal(t, tc.code, e.Code)
			require.ErrorIs(t, e, tc.err)
		})
	}
}

// With --sql, pending steps are the script it printed, so the command exits 0;
// every other outcome keeps its code.
func TestMigrateCmdSQL(t *testing.T) {
	t.Parallel()

	pending := errors.Join(fmt.Errorf("store [a]: %w", migrate.ErrPending), fmt.Errorf("store [b]: %w", migrate.ErrPending))
	for name, tc := range map[string]struct {
		err  error
		code int // 0: no error
	}{
		"current":                         {nil, 0},
		"pending":                         {pending, 0},
		"go step":                         {errors.Join(pending, migrate.ErrGoStep), ExitGoStep},
		"too new":                         {migrate.ErrSchemaTooNew, ExitSchemaTooNew},
		"older opener":                    {migrate.ErrOlderOpener, ExitOlderOpener},
		"sqlite":                          {errors.New("the SQL script supports Postgres only"), ExitFailed},
		"required contract step left out": {errors.Join(pending, fmt.Errorf("store [c]: %w", migrate.ErrContractPending)), ExitPending},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newFakeNode()
			n.migrateErr = tc.err
			cmd := nodeCmd(n, nil)
			cmd.SetArgs([]string{"migrate", "--sql"})
			err := cmd.Execute()
			if tc.code == 0 {
				require.NoError(t, err)
				return
			}
			var e *ExitError
			require.ErrorAs(t, err, &e)
			require.Equal(t, tc.code, e.Code)
		})
	}
}

// Invalid arguments exit 2 without calling the migrator; --help never calls it.
func TestMigrateCmdUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"migrate", "extra"}, {"migrate", "--force"}, {"migrate", "--check=maybe"}, {"migrate", "--check", "--forget-opener", "n"}, {"migrate", "--sql", "--forget-opener", "n"}} {
		n := newFakeNode()
		cmd := nodeCmd(n, nil)
		cmd.SetArgs(args)
		cmd.SetErr(io.Discard)
		var e *ExitError
		require.ErrorAs(t, cmd.Execute(), &e, "%v", args)
		require.Equal(t, ExitUsage, e.Code, "%v", args)
		require.Empty(t, n.checkOnly, "%v called the migrator", args)
	}

	n := newFakeNode()
	cmd := nodeCmd(n, nil)
	cmd.SetArgs([]string{"migrate", "--help"})
	cmd.SetOut(io.Discard)
	require.NoError(t, cmd.Execute())
	require.Empty(t, n.checkOnly)
}
