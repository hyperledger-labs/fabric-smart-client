/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package logging

import (
	"strings"
	"testing"

	"github.com/hyperledger/fabric-lib-go/common/flogging/floggingtest"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestNewTestLogger_ContextMethods checks that every level-guarded *Context method of the
// test logger records exactly one entry, at its level, with the message formatted.
func TestNewTestLogger_ContextMethods(t *testing.T) {
	t.Parallel()
	for _, m := range contextMethods() {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			l, r := newTestLogger(t)

			m.call(l, t.Context())

			entries := r.Entries()
			require.Len(t, entries, 1)
			want := "hello world"
			if m.structured {
				want = "hello"
			}
			require.Equal(t, []string{want}, r.Messages())
			require.Contains(t, entries[0], " "+strings.ToUpper(m.level.String())[:4]+" ")
		})
	}
}

// newTestLogger is loggingtest.NewTestLogger for the tests of this package, which
// cannot import loggingtest.
func newTestLogger(tb testing.TB) (Logger, *floggingtest.Recorder) {
	tb.Helper()
	var zl *zap.Logger
	_, r := floggingtest.NewTestLogger(tb, func(_ *floggingtest.RecordingCore, l *zap.Logger) *zap.Logger {
		zl = l
		return l
	})
	return newZapLogger(zl.Core(), ""), r
}
