/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package comm

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"

// HostNode is a comm node with the ID and address its peers open sessions to it by.
type HostNode struct {
	*P2PNode
	ID      driver.PeerID
	Address driver.PeerIPAddress
}
