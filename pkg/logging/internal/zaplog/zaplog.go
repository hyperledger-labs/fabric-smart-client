/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package zaplog lets pkg/logging/loggingtest build a logger of pkg/logging on
// a zap core, without pkg/logging exporting a zap type.
package zaplog

import "go.uber.org/zap/zapcore"

// NewLogger returns a logging.Logger that writes to core. Its result is typed
// any because this package cannot import pkg/logging. pkg/logging sets it
// when it is initialised.
var NewLogger func(core zapcore.Core) any
