/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package session

import "github.com/hyperledger-labs/fabric-smart-client/pkg/errors"

// ErrClosed reports a closed session. A send on a closed session returns it wrapped with the
// session ID, and ReadMessage, ReadFirstMessage and the receives of JSONSession return it when
// the session closes before a message arrives. Match it with errors.Is.
var ErrClosed = errors.New("session closed")
