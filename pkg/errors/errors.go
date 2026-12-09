/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package errors provides helpers for creating, annotating, wrapping, and joining
// errors, which record a stack trace, and for inspecting the errors they wrap.
// [Is] and [As] follow the standard library.
package errors

import (
	stderrors "errors"

	"github.com/cockroachdb/errors"
)

// Join returns an error that wraps the given errors.
func Join(errs ...error) error {
	return errors.Join(errs...)
}

// Cause returns the underlying cause of the error, if possible.
func Cause(err error) error {
	return errors.Cause(err)
}

// Is reports whether source, or any error it wraps, is target, as the standard
// library's errors.Is does: two different errors with the same message are not
// equal. It is false when source or target is nil.
func Is(source, target error) bool {
	return source != nil && target != nil && stderrors.Is(source, target)
}

// As finds the first error in err's tree that matches target, and if one is
// found, sets target to that error and returns true. It follows the standard
// library's errors.As, and panics as it does when target is not a non-nil
// pointer to a type that implements error or to an interface.
func As(err error, target any) bool {
	return stderrors.As(err, target)
}

// Wrapf wraps err with a message built from format and args, and records a
// stack trace. It returns nil when err is nil.
func Wrapf(err error, format string, args ...any) error {
	return errors.Wrapf(err, format, args...)
}

// WithMessagef annotates err with the format specifier.
func WithMessagef(err error, format string, args ...any) error {
	return errors.WithMessagef(err, format, args...)
}

// WithMessage annotates err with message.
func WithMessage(err error, message string) error {
	return errors.WithMessage(err, message)
}

// Wrap wraps err with message and records a stack trace. It returns nil when
// err is nil.
func Wrap(err error, message string) error {
	return errors.Wrap(err, message)
}

// Errorf formats according to a format specifier and returns the string
// as a value that satisfies error.
// Errorf also records the stack trace at the point it was called.
func Errorf(format string, args ...any) error {
	return errors.Errorf(format, args...)
}

// New returns an error with the supplied message.
// New also records the stack trace at the point it was called.
func New(msg string) error {
	return errors.New(msg)
}
