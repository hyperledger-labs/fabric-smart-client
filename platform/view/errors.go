/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import "github.com/hyperledger-labs/fabric-smart-client/pkg/errors"

var (
	// ErrServiceNotFound occurs when a service is not found in a service provider.
	ErrServiceNotFound = errors.New("service not found")
	// ErrResponderNotFound occurs when no responder view is found for an initiator.
	ErrResponderNotFound = errors.New("responder not found")
	// ErrViewExecutionFailed is wrapped by the error returned when a view panics, and by the
	// error a view service client returns when the view fails or the view service answers with
	// an error response. [Context.RunView] returns the error a view's Call returns as is, not
	// wrapped in ErrViewExecutionFailed.
	ErrViewExecutionFailed = errors.New("failed running view")
	// ErrDenied occurs when a policy refuses a request whose caller is authenticated.
	ErrDenied = errors.New("access denied")
	// ErrCancelledByShutdown occurs when a node's shutdown cancels an initiator view that was
	// still running at the end of the drain. The view may have had effects before it was
	// cancelled, such as a submitted transaction that still commits, so its outcome must be
	// checked rather than the view retried.
	ErrCancelledByShutdown = errors.New("view cancelled by node shutdown")
)
