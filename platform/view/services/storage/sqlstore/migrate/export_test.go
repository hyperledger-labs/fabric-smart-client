/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package migrate

import (
	"testing"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
)

// SetLockIntervals shortens the Postgres lock polling and logging intervals for t.
func SetLockIntervals(t *testing.T, poll, log time.Duration) {
	t.Helper()
	oldPoll, oldLog := lockPollInterval, lockLogInterval
	lockPollInterval, lockLogInterval = poll, log
	t.Cleanup(func() { lockPollInterval, lockLogInterval = oldPoll, oldLog })
}

// RecordLogs replaces the package logger for t and returns the recorder.
func RecordLogs(t *testing.T) *loggingtest.Recorder {
	t.Helper()
	l, r := loggingtest.NewTestLogger(t)
	old := logger
	logger = l
	t.Cleanup(func() { logger = old })
	return r
}

// LockKey is lockKey.
var LockKey = lockKey

// OnStepCommitted makes every migrator of store call hook with the version of each step it
// commits, until t ends.
func OnStepCommitted(t *testing.T, store string, hook func(version int)) {
	t.Helper()
	stepCommitted.Store(store, hook)
	t.Cleanup(func() { stepCommitted.Delete(store) })
}
