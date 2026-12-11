/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// ACLChecker checks signed proposals against the access control policies of a channel.
type ACLChecker struct {
	ch driver.ChannelMembership
}

func newACLChecker(ch driver.ChannelMembership) *ACLChecker {
	return &ACLChecker{ch: ch}
}

// CheckACL checks that the creator of signedProp satisfies the channel's policy for
// proposals to a peer (the Peer/Propose resource). On a Fabric network, which does not
// enforce ACLs, it returns driver.ErrNotImplemented.
func (c *ACLChecker) CheckACL(signedProp *SignedProposal) error {
	return c.ch.CheckACL(signedProp.s)
}
