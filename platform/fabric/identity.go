/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// IdentityProvider gives the identities the node knows on a network.
type IdentityProvider struct {
	localMembership driver.LocalMembership
	ip              driver.IdentityProvider
}

// DefaultIdentity returns the node's default identity on the network, or nil if none
// has been loaded yet.
func (i *IdentityProvider) DefaultIdentity() view.Identity {
	return i.localMembership.DefaultIdentity()
}

// Identity returns the identity of the endpoint resolver that label names, and an
// error if there is none.
func (i *IdentityProvider) Identity(label string) (view.Identity, error) {
	return i.ip.Identity(label)
}
