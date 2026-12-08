/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package loggingtest_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
)

func TestNewTestLogger_StructuredContextFields(t *testing.T) {
	t.Parallel()
	l, r := loggingtest.NewTestLogger(t)

	l.InfowContext(t.Context(), "hello", "k", "v")

	entries := r.Entries()
	require.Len(t, entries, 1)
	require.True(t, strings.HasSuffix(entries[0], "hello k=v"), entries[0])
	r.Reset()
	require.Empty(t, r.Messages())
}

// TestNewTestLogger_Caller checks that entries report the function that called the log
// method, for plain and *Context calls, on the logger and on loggers derived from it. The
// recorder's format prints that function's short name as "<name> ->".
func TestNewTestLogger_Caller(t *testing.T) {
	t.Parallel()
	base, r := loggingtest.NewTestLogger(t)

	for _, l := range []logging.Logger{base, base.Named("child"), base.With("k", "v"), base.Named("a").With("k", "v").Named("b")} {
		l.Infof("plain")
		l.InfofContext(t.Context(), "ctx")
	}

	entries := r.Entries()
	require.Len(t, entries, 8)
	for _, e := range entries {
		require.Contains(t, e, " TestNewTestLogger_Caller -> ")
	}
}
