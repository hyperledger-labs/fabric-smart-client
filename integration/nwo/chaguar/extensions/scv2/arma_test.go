/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The consenter colours the level and the function name of its log lines, so the pattern
// matches a line only without its colour codes.
func TestConsenterCommitted(t *testing.T) {
	t.Parallel()

	line := []byte("  [x-orderer] \x1b[34m2026-12-20 23:10:29.943 UTC 0063 INFO\x1b[0m [Consensus4] \x1b[34;1mprocessCommits\x1b[0m -> 4 collected 2 commits from [3 2]\r\n")
	plain := ansiEscape.ReplaceAll(line, nil)
	require.True(t, consenterCommitted(4).Match(plain))
	require.False(t, consenterCommitted(3).Match(plain), "a commit of party 4 is not one of party 3")
	require.False(t, consenterCommitted(4).Match(line), "the colour codes split the line")

	other := []byte("[Consensus1] processCommits -> 1 collected 2 commits from [2 4]")
	require.False(t, consenterCommitted(4).Match(other), "commits that party 4 sent are not commits it collected")
}
