/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type Channel struct {
	subscriber vdriver.Subscriber
	fns        driver.FabricNetworkService
	ch         driver.Channel
	committer  *Committer
}

// NewChannel wraps ch, a channel of the driver. Nodes get their channels from
// the NetworkService; SDKs and tests built on FSC use NewChannel to wrap their own
// driver.Channel.
func NewChannel(
	subscriber vdriver.Subscriber,
	fns driver.FabricNetworkService,
	ch driver.Channel,
) *Channel {
	return &Channel{subscriber: subscriber, fns: fns, ch: ch, committer: newCommitter(ch)}
}

func (c *Channel) Name() string {
	return c.ch.Name()
}

func (c *Channel) Vault() *Vault {
	return newVault(c.ch)
}

func (c *Channel) Ledger() *Ledger {
	return &Ledger{l: c.ch.Ledger()}
}

func (c *Channel) MSPManager() *MSPManager {
	return &MSPManager{ch: c.ch.ChannelMembership()}
}

// ConfigSequence returns the sequence number of the channel configuration this
// node currently holds. It is 0 for the channel's genesis configuration and
// increases by one for every configuration update the node has applied, so a
// caller can tell whether a configuration change has reached this node yet. A
// channel with no configuration in force reports driver.ErrNotInitialized or
// driver.ErrConfigRejected instead.
func (c *Channel) ConfigSequence() (uint64, error) {
	return c.ch.ChannelMembership().ConfigSequence()
}

// ChannelKey returns the key that identifies this channel to other nodes: the
// platform, the channel name and the header hash of block 0. It reads block 0 from
// the ledger under ctx on the first call.
func (c *Channel) ChannelKey(ctx context.Context) (*driver.ChannelKey, error) {
	return c.ch.ChannelKey(ctx)
}

// ACLChecker returns the ACLChecker of the channel.
func (c *Channel) ACLChecker() *ACLChecker {
	return newACLChecker(c.ch.ChannelMembership())
}

func (c *Channel) Committer() *Committer {
	return c.committer
}

func (c *Channel) Finality() *Finality {
	return &Finality{finality: c.ch.Finality()}
}

func (c *Channel) Chaincode(name string) *Chaincode {
	return &Chaincode{
		fns:           c.fns,
		chaincode:     c.ch.ChaincodeManager().Chaincode(name),
		EventListener: newEventListener(c.subscriber, name),
	}
}

func (c *Channel) Delivery() *Delivery {
	return &Delivery{delivery: c.ch.Delivery()}
}

func (c *Channel) MetadataService() *MetadataService {
	return &MetadataService{ms: c.ch.MetadataService()}
}
