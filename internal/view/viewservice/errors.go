/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var (
	// ErrContextNotFound occurs when a view context is not found.
	ErrContextNotFound = errors.New("context not found")
	// ErrSessionNotFound occurs when a communication session is not found.
	ErrSessionNotFound = errors.New("session not found")
	// ErrNotResponderContext occurs when an incoming session names a context that this node did
	// not create to respond, such as an initiator context.
	ErrNotResponderContext = errors.New("not a responder context")
	// ErrInvalidSessionID occurs when an incoming session has an empty session ID.
	ErrInvalidSessionID = errors.New("invalid session ID")
	// ErrContextConversionFailed occurs when a context cannot be converted to another type.
	ErrContextConversionFailed = errors.New("context conversion failed")
	// ErrInvalidView occurs when a view is invalid or nil.
	ErrInvalidView = errors.New("invalid view")
	// ErrInvalidIdentity occurs when an identity is invalid or nil.
	ErrInvalidIdentity = errors.New("invalid identity")
)
