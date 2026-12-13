/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package commtest_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/commtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
)

// stubEnv makes TestStubHost run; only TestRunFailsOnStubHost sets it, in its child process.
const stubEnv = "FSC_COMMTEST_STUB_HOST"

// stubHost starts, but opens no stream.
type stubHost struct{ id driver.PeerID }

func (h stubHost) PeerID() driver.PeerID                             { return h.id }
func (stubHost) Start(context.Context, func(driver.P2PStream)) error { return nil }
func (stubHost) StreamHash(driver.StreamInfo) driver.StreamHash      { return "" }
func (stubHost) Close() error                                        { return nil }

func (stubHost) NewStream(context.Context, driver.StreamInfo) (driver.P2PStream, error) {
	return nil, errors.New("stub host opens no stream")
}

func TestStubHost(t *testing.T) { //nolint:paralleltest // runs alone, in the child process of TestRunFailsOnStubHost
	if os.Getenv(stubEnv) == "" {
		t.Skip("runs as the child process of TestRunFailsOnStubHost")
	}
	commtest.Run(t, func(_ testing.TB, n int) ([]driver.P2PHost, []driver.PeerIPAddress) {
		hosts := make([]driver.P2PHost, n)
		addresses := make([]driver.PeerIPAddress, n)
		for i := range n {
			hosts[i] = stubHost{id: fmt.Sprintf("stub%d", i)}
			addresses[i] = fmt.Sprintf("stub%d:0", i)
		}
		return hosts, addresses
	})
}

// TestRunFailsOnStubHost runs the SessionsNodes round of Run on hosts that open no stream, in a
// child process, and expects the round to fail.
func TestRunFailsOnStubHost(t *testing.T) {
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestStubHost$/^SessionsNodes$", "-test.timeout=2m") //nolint:gosec // re-runs this test binary
	cmd.Env = append(os.Environ(), stubEnv+"=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "the child passed:\n%s", out)
	require.Contains(t, string(out), "--- FAIL: TestStubHost/SessionsNodes", "the child did not fail the round:\n%s", out)
}
