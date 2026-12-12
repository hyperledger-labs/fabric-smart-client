/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package logging is the logging of FSC and of the applications built on it.
// [MustGetLogger] and [GetLogger] return a [Logger] named after the calling
// package; logging.spec sets the level of each logger name. [Init] configures
// the format, spec and writer for the whole process, [SetHandler] replaces
// the backend with a [log/slog] handler, and [Handler] routes an application's
// own slog lines through the same levels. Helpers such as [Base64],
// [SHA256Base64] and [Keys] return values that are formatted only when a line
// is written.
package logging
