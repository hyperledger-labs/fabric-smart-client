/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package services

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

var logger = logging.MustGetLogger()

type clientFactory interface {
	NewPeerClient(cc grpcconn.ConnectionConfig) (PeerClient, error)
	NewOrdererClient(cc grpcconn.ConnectionConfig) (OrdererClient, error)
}

type ClientFactory struct {
	factory clientFactory
}

func NewClientFactory(configService driver.ConfigService, signer driver.Signer) *ClientFactory {
	return &ClientFactory{factory: NewCachingClientFactory(configService, signer)}
}

func (c *ClientFactory) NewPeerClient(cc grpcconn.ConnectionConfig) (PeerClient, error) {
	return c.factory.NewPeerClient(cc)
}

func (c *ClientFactory) NewOrdererClient(cc grpcconn.ConnectionConfig) (OrdererClient, error) {
	return c.factory.NewOrdererClient(cc)
}
