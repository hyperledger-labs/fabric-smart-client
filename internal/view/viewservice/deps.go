/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// SessionFactory is used to create new communication sessions.
//
//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o mock/session_factory.go -fake-name SessionFactory . SessionFactory
type SessionFactory interface {
	// NewSession returns a new session for the given arguments.
	NewSession(caller, contextID, endpoint string, pkid []byte) (view.Session, error)
}
