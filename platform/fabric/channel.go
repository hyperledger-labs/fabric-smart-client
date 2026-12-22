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

// Channel gives access to the services of one channel of a Fabric network. Get
// it from [NetworkService.Channel].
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

// Name returns the name of the channel.
func (c *Channel) Name() string {
	return c.ch.Name()
}

// Vault returns the vault of the channel.
func (c *Channel) Vault() *Vault {
	return newVault(c.ch)
}

// Ledger returns the ledger of the channel.
func (c *Channel) Ledger() *Ledger {
	return &Ledger{l: c.ch.Ledger()}
}

// MSPManager returns the MSPs of the channel.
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

// Committer returns the committer of the channel.
func (c *Channel) Committer() *Committer {
	return c.committer
}

// Finality returns the finality service of the channel.
func (c *Channel) Finality() *Finality {
	return &Finality{finality: c.ch.Finality()}
}

// Chaincode returns the chaincode called name on the channel, or nil if the channel
// has no chaincodes, as on a Chaguar network.
func (c *Channel) Chaincode(name string) *Chaincode {
	manager := c.ch.ChaincodeManager()
	if manager == nil {
		return nil
	}
	return &Chaincode{
		fns:           c.fns,
		chaincode:     manager.Chaincode(name),
		EventListener: newEventListener(c.subscriber, name),
	}
}

// Delivery returns the delivery service of the channel.
func (c *Channel) Delivery() *Delivery {
	return &Delivery{delivery: c.ch.Delivery()}
}

// MetadataService returns the store of the channel's transient data.
func (c *Channel) MetadataService() *MetadataService {
	return &MetadataService{ms: c.ch.MetadataService()}
}
