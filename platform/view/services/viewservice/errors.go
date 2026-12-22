/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var (
	// ErrFactoryNotFound occurs when no factory is found for a given view ID.
	ErrFactoryNotFound = errors.New("no factory found for id")
	// ErrViewNotFound occurs when a view is not found.
	ErrViewNotFound = errors.New("view not found")
	// ErrViewInstantiationFailed occurs when a view cannot be instantiated.
	ErrViewInstantiationFailed = errors.New("failed instantiating view")
	// ErrCommandHeaderInvalid occurs when a command header is invalid or missing required fields,
	// or when the view service has already accepted the same command.
	ErrCommandHeaderInvalid = errors.New("command header invalid")
	// ErrCommandNotRecognized occurs when a command type is not recognized.
	ErrCommandNotRecognized = errors.New("command type not recognized")
	// ErrIdentityNotRecognized occurs when an identity is not recognized.
	ErrIdentityNotRecognized = errors.New("identity not recognized")
)
