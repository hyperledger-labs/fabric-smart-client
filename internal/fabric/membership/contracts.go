/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package membership

import (
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// MembershipService is a ChannelMembership that also holds the channel
// configuration its answers come from: Update installs a new configuration, and
// OrdererConfig reads the ordering service settings from the one in force.
type MembershipService interface {
	driver.ChannelMembership
	// Update installs the channel configuration carried by env, replacing the
	// one currently in force. If env is rejected, the previously installed
	// configuration is left in place, so a bad update cannot leave the service
	// with no configuration at all.
	Update(env *cb.Envelope) error
	// OrdererConfig returns the consensus type and the orderer endpoints in the
	// current channel configuration, with the TLS settings from cs applied. It
	// fails if the configuration carries no orderer section, and reports
	// driver.ErrNotInitialized or driver.ErrConfigRejected while none is in force.
	OrdererConfig(cs config.Network) (string, []*grpcconn.ConnectionConfig, error)
}
