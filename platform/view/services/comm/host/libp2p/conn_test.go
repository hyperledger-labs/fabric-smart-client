/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import (
	"context"
	"testing"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/io"
)

// node is a comm node as io.SessionTwoParties sees it.
type node struct {
	*comm.HostNode
}

func (n node) ID() string      { return n.HostNode.ID }
func (n node) Address() string { return n.HostNode.Address }

func TestSessionTwoParties(t *testing.T) {
	t.Parallel()
	a, b := setupTwoNodes(t)
	defer func() { _ = a.Stop(context.Background()) }()
	defer func() { _ = b.Stop(context.Background()) }()
	io.SessionTwoParties(t, node{a}, node{b})
}
