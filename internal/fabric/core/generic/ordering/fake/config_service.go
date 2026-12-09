/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type ConfigService struct {
	driver.ConfigService
	OrderersValue    []*grpcconn.ConnectionConfig
	PoolSizeValue    int
	RetriesValue     int
	NetworkNameValue string
	// RetryIntervalValue is returned by BroadcastRetryInterval.
	RetryIntervalValue time.Duration
}

func (c *ConfigService) SetConfigOrderers(orderers []*grpcconn.ConnectionConfig) error {
	c.OrderersValue = orderers
	return nil
}

func (c *ConfigService) OrdererConnectionPoolSize() int {
	return c.PoolSizeValue
}

func (c *ConfigService) BroadcastNumRetries() int {
	return c.RetriesValue
}

func (c *ConfigService) BroadcastRetryInterval() time.Duration {
	return c.RetryIntervalValue
}

func (c *ConfigService) NetworkName() string {
	return c.NetworkNameValue
}

func (c *ConfigService) Orderers() []*grpcconn.ConnectionConfig {
	return c.OrderersValue
}

func (c *ConfigService) PickOrderer() *grpcconn.ConnectionConfig {
	if len(c.OrderersValue) > 0 {
		return c.OrderersValue[0]
	}
	return nil
}

func (*ConfigService) ReportFailure(string) {}
