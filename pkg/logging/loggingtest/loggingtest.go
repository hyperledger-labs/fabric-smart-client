/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package loggingtest provides a logger that records what is written to it, so
// tests can assert on log output.
package loggingtest

import (
	"testing"

	"github.com/hyperledger/fabric-lib-go/common/flogging/floggingtest"
	"go.uber.org/zap"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/internal/zaplog"
)

// Recorder holds what a logger from [NewTestLogger] wrote.
type Recorder struct{ r *floggingtest.Recorder }

// Entries returns the recorded lines, oldest first, each with the logger name, the
// calling function, the level and the message, followed by the fields as key=value.
func (r *Recorder) Entries() []string { return r.r.Entries() }

// Messages returns the messages of the recorded lines, oldest first, without fields.
func (r *Recorder) Messages() []string { return r.r.Messages() }

// Reset discards the recorded lines.
func (r *Recorder) Reset() { r.r.Reset() }

// NewTestLogger returns a logging.Logger that records what is written to it at every
// level. It ignores logging.spec and logging.SetHandler. Its entries, like those of
// loggers derived with Named or With, report the caller of the log method.
func NewTestLogger(tb testing.TB) (logging.Logger, *Recorder) {
	tb.Helper()
	var zl *zap.Logger
	// The option sees the zap logger floggingtest built, before it is wrapped in a
	// FabricLogger.
	_, r := floggingtest.NewTestLogger(tb, func(_ *floggingtest.RecordingCore, l *zap.Logger) *zap.Logger {
		zl = l
		return l
	})
	l, ok := zaplog.NewLogger(zl.Core()).(logging.Logger)
	if !ok {
		tb.Fatal("pkg/logging's zap logger constructor returned no logging.Logger")
	}
	return l, &Recorder{r: r}
}
