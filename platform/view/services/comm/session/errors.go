/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package session

import "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"

// ErrClosed reports a closed session. A send on a closed session returns it wrapped with the
// session ID, and a view that waits for an answer returns it when the session closes first.
// Match it with errors.Is.
var ErrClosed = errors.New("session closed")
