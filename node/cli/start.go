/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package cli

import (
	"context"
	stderrors "errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/hyperledger-labs/fabric-smart-client/node/internal/profile"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/migrate"
)

const (
	nodeFuncName = "node"
	nodeCmdDes   = "Operate a fabric smart client node: start, migrate, peers."
)

var logger = logging.MustGetLogger()

// nodeCmd returns the `node` command.
func nodeCmd(n fscNode, setup func() error) *cobra.Command {
	nodeCmd := &cobra.Command{
		Use:   nodeFuncName,
		Short: fmt.Sprint(nodeCmdDes),
		Long:  fmt.Sprint(nodeCmdDes),
	}
	nodeCmd.AddCommand(startCmd(n, setup), migrateCmd(n), peersCmd(n))
	return nodeCmd
}

// Exit codes of `node migrate` and `node peers --check`.
const (
	// ExitFailed means the command could not run, a store could not be
	// checked or migrated (configuration, connection, lock or step failure),
	// or `node peers --check` could not reach a peer.
	ExitFailed = 1
	// ExitUsage means invalid arguments; no store was opened and no peer dialed.
	ExitUsage = 2
	// ExitPending means --check found steps pending, or a store requires a
	// contract step that has not run.
	ExitPending = 10
	// ExitSchemaTooNew means a store was migrated by a newer binary.
	ExitSchemaTooNew = 11
	// ExitOlderOpener means --contract found a store opened by a binary that
	// lacks a pending contract step.
	ExitOlderOpener = 12
	// ExitGoStep means --sql found a pending step that runs Go code on an
	// existing store; run node migrate for it.
	ExitGoStep = 13
	// ExitIncompatible means `node peers --check` found a peer this binary cannot talk to.
	ExitIncompatible = 14
)

// ExitError is an error that sets the process exit code; Execute exits with
// Code, see ExitCode.
type ExitError struct {
	// Code is the process exit code.
	Code int
	// Err is the error that caused the exit, or nil.
	Err error
}

// Error returns the message of Err, or "exit code" and Code when Err is nil.
func (e *ExitError) Error() string {
	if e.Err == nil {
		return "exit code " + strconv.Itoa(e.Code)
	}
	return e.Err.Error()
}

// Unwrap returns Err.
func (e *ExitError) Unwrap() error { return e.Err }

// migrateExitCode returns the exit code of a Migrate error. A joined error, such as
// one per failing store, gives ExitFailed if any part is neither pending, too
// new, blocked by an older opener nor stopped at a Go step, since the check is
// then incomplete; otherwise ExitSchemaTooNew if any part is too new; otherwise
// ExitOlderOpener if any part is blocked; otherwise ExitGoStep if any part
// stopped at a Go step; otherwise ExitPending.
func migrateExitCode(err error) int {
	tooNew, older, goStep, failed := false, false, false, false
	var walk func(error)
	walk = func(err error) {
		for e := err; e != nil; e = stderrors.Unwrap(e) {
			if m, ok := e.(interface{ Unwrap() []error }); ok {
				for _, c := range m.Unwrap() {
					walk(c)
				}
				return
			}
		}
		switch {
		case errors.Is(err, migrate.ErrSchemaTooNew):
			tooNew = true
		case errors.Is(err, migrate.ErrOlderOpener):
			older = true
		case errors.Is(err, migrate.ErrGoStep):
			goStep = true
		case !errors.Is(err, migrate.ErrPending):
			failed = true
		}
	}
	walk(err)
	switch {
	case failed:
		return ExitFailed
	case tooNew:
		return ExitSchemaTooNew
	case older:
		return ExitOlderOpener
	case goStep:
		return ExitGoStep
	default:
		return ExitPending
	}
}

func usageError(_ *cobra.Command, err error) error { return &ExitError{Code: ExitUsage, Err: err} }

func migrateCmd(m fscNode) *cobra.Command {
	var (
		check, contract, sql bool
		forget               []string
	)
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Runs the pending schema steps of every store and exits.",
		Long: `Opens every store the node uses, without starting servers, P2P or delivery, and runs
their pending schema steps up to the first contract step. With --contract it also runs
contract steps, which binaries without them cannot read, once no such binary opens the store.
With --check it runs no step and lists every pending step. With --sql it runs no step and
prints the pending steps of every store as a SQL script on stdout (Postgres only).
The command reads the node's full configuration, including its identities.

Exit codes: 0 every store is current (or has been migrated, or with --sql its script was
printed), 10 steps are pending (--check) or a store requires a contract step that has not
run, 11 a store's schema is newer than this binary, 12 a binary without a pending contract
step opens a store (--contract), 13 --sql found a pending step that runs Go code on an
existing store (run node migrate for it), 1 the command failed, 2 invalid arguments.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				return usageError(cmd, errors.Errorf("unexpected arguments %q", args))
			}
			if (check || sql) && len(forget) > 0 {
				return usageError(cmd, errors.New("--forget-opener changes the database; it cannot be combined with --check or --sql"))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			var opts []migrate.Option
			if contract {
				opts = append(opts, migrate.WithContract())
			}
			if len(forget) > 0 {
				opts = append(opts, migrate.WithForgetOpeners(forget...))
			}
			if check {
				opts = append(opts, migrate.WithCheckOnly())
			}
			if sql {
				opts = append(opts, migrate.WithSQLOutput(cmd.OutOrStdout()))
			}
			// No signal handler: a migrator waiting for the lock must die on SIGTERM.
			if err := m.Migrate(cmd.Context(), opts...); err != nil {
				code := migrateExitCode(err)
				// With --sql, the pending steps are the ones the script holds, unless
				// it leaves out a contract step the binary requires.
				if !sql || code != ExitPending || errors.Is(err, migrate.ErrContractPending) {
					return &ExitError{Code: code, Err: err}
				}
				logger.Infof("schema script printed")
				return nil
			}
			if check || sql {
				logger.Infof("no schema steps pending")
			} else {
				logger.Infof("schema migration done")
			}
			return nil
		},
	}
	cmd.SetFlagErrorFunc(usageError)
	cmd.Flags().BoolVar(&check, "check", false, "run no step; list pending steps and exit 10 if there are any")
	cmd.Flags().BoolVar(&contract, "contract", false, "also run contract steps; with --check, count pending contract steps as pending; with --sql, print them")
	cmd.Flags().BoolVar(&sql, "sql", false, "run no step; print the pending steps of every store as a SQL script on stdout (Postgres only); exit 13 at a step that runs Go code on an existing store")
	cmd.Flags().StringArrayVar(&forget, "forget-opener", nil, "delete the opener rows of this FSC node id before migrating, for a node none of whose replicas runs a binary without the contract step anymore; repeatable")
	return cmd
}

func startCmd(n fscNode, setup func() error) *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Starts the fabric smart client node.",
		Long:  `Starts the fabric smart client node that interacts with the network.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 {
				return errors.New("trailing args detected")
			}
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			return serve(cmd.Context(), n, setup)
		},
	}
}

// serve installs the node, runs setup, starts the node and stops it on SIGINT or SIGTERM; a
// second signal cancels the context of that Stop, which skips the rest of the drain and the
// waits of the teardown. It stops the node if a step fails. The cancellation of ctx does not
// reach Stop. Until the node has started, SIGINT and SIGTERM end the process at once, without
// stopping the node.
func serve(ctx context.Context, n fscNode, setup func() error) error {
	// config path
	configPath := os.Getenv("FSCNODE_CFG_PATH")
	if configPath == "" {
		configPath = "./"
	}

	// profile
	enableProfile := false
	enableProfileStr := os.Getenv("FSCNODE_PROFILER")
	if len(enableProfileStr) != 0 {
		var err error
		enableProfile, err = strconv.ParseBool(enableProfileStr)
		if err != nil {
			logger.Infof("Error parsing boolean environment variable FSCNODE_PROFILER: %s\n", err.Error())
		}
	}

	if enableProfile {
		logger.Infof("Profiling enabled")
		profiler, err := profile.New(profile.WithPath(configPath), profile.WithAll())
		if err != nil {
			// Cobra's error printing is silenced; this line is the node's report of the
			// failure.
			logger.Errorf("error creating profiler: [%s]", err)
			return err
		}
		// start profiler
		if err := profiler.Start(); err != nil {
			// Cobra's error printing is silenced; this line is the node's report of the
			// failure.
			logger.Errorf("error starting profiler: [%s]", err)
			return err
		}

		defer profiler.Stop()
	}

	if err := start(ctx, n, setup); err != nil {
		// Cobra's error printing is silenced; this line is the node's report of the
		// failure.
		logger.Errorf("Failed starting platform [%s]", err)
		stop(context.WithoutCancel(ctx), n)
		return err
	}

	// Only now: a node that waits during start-up, such as for the migration lock, must die
	// on SIGTERM. Not signal.NotifyContext: it reports only the first signal, and a second one
	// must cancel the context of n.Stop.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	logger.Infof("Started peer with ID=[%s]", n.ID())

	<-signals
	logger.Infof("Received signal, exiting...")
	stopCtx, skip := context.WithCancel(context.WithoutCancel(ctx))
	defer skip()
	go func() {
		select {
		case <-signals:
			logger.Infof("Received second signal, stopping without waiting...")
			skip()
		case <-stopCtx.Done():
		}
	}()
	stop(stopCtx, n)

	return nil
}

// stop stops n and logs what Stop reports. A shutdown that was cut short or left an SDK
// failing does not change the exit code: the node was asked to stop and has stopped serving.
func stop(ctx context.Context, n fscNode) {
	if err := n.Stop(ctx); err != nil {
		logger.Warnf("node stopped with errors: %s", err)
	}
}

func start(ctx context.Context, n fscNode, setup func() error) error {
	if err := n.Install(ctx); err != nil {
		return err
	}
	if setup != nil {
		if err := setup(); err != nil {
			return err
		}
	}
	return n.Start(ctx)
}
