/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"

// ConfigService gives the configuration of a network. Get it from
// [NetworkService.ConfigService].
type ConfigService struct {
	confService driver.ConfigService
}

// DriverName returns the name of the driver that serves the network.
func (s *ConfigService) DriverName() string {
	return s.confService.DriverName()
}

// DefaultChannel returns the name of the network's default channel.
func (s *ConfigService) DefaultChannel() string {
	return s.confService.DefaultChannel()
}

// ChannelIDs returns the names of the channels configured for this network.
func (s *ConfigService) ChannelIDs() []string {
	return s.confService.ChannelIDs()
}
