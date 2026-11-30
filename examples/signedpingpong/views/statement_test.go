/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

func TestStatementBytes(t *testing.T) {
	t.Parallel()

	b := statement{tag: "ab", sessionID: "c"}.bytes()
	require.Equal(t, byte(0x00), b[0])
	require.NotEqual(t, b, statement{tag: "a", sessionID: "bc"}.bytes())
}

func TestOutgoingIsIncomingOnTheOtherSide(t *testing.T) {
	t.Parallel()

	alice := view.SessionInfo{ID: "s", LocalPKID: []byte("alice"), RemotePKID: []byte("bob")}
	bob := view.SessionInfo{ID: "s", LocalPKID: []byte("bob"), RemotePKID: []byte("alice")}

	require.Equal(t, outgoing(pingTag, alice, "t").bytes(), incoming(pingTag, bob, "t").bytes())
	require.NotEqual(t, outgoing(pingTag, alice, "t").bytes(), outgoing(pingTag, bob, "t").bytes())
}
