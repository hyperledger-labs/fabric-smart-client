/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// Committer registers namespaces and transaction finality listeners with the
// committer of a channel. Get it from [Channel.Committer].
type Committer struct {
	committer driver.Committer
}

func newCommitter(ch driver.Channel) *Committer {
	return &Committer{committer: ch.Committer()}
}

// ProcessNamespace registers namespaces whose transactions are committed even if this node
// holds no record of them, such as transactions it did not take part in. On a Fabric
// network, a node that lost its vault replays the channel from the genesis block and
// rebuilds the transactions of a registered namespace, together with those whose envelope
// it already stores and those that read a key containing "initialized". On a Chaguar network
// it does nothing and returns nil.
func (c *Committer) ProcessNamespace(nss ...string) error {
	return c.committer.ProcessNamespace(nss...)
}

// AddFinalityListener registers a listener for transaction status for the passed transaction id.
// The listener is called asynchronously, also when the status is already valid or invalid.
// When the listener is invoked, then it is also removed.
// The transaction id must not be empty.
func (c *Committer) AddFinalityListener(ctx context.Context, txID string, listener driver.FinalityListener) error {
	return c.committer.AddFinalityListener(ctx, txID, listener)
}

// RemoveFinalityListener unregisters the passed listener.
func (c *Committer) RemoveFinalityListener(ctx context.Context, txID string, listener driver.FinalityListener) error {
	return c.committer.RemoveFinalityListener(ctx, txID, listener)
}
