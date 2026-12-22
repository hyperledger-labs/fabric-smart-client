/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"testing"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
)

// RecordLogs replaces the package logger for t and returns the recorder.
func RecordLogs(t *testing.T) *loggingtest.Recorder {
	t.Helper()
	l, r := loggingtest.NewTestLogger(t)
	old := logger
	logger = l
	t.Cleanup(func() { logger = old })
	return r
}

// MaxCatchUp is the number of configurations one catch-up may walk through.
const MaxCatchUp = maxCatchUp
