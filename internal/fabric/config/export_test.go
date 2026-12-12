/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

const EndpointCooldown = endpointCooldown

var CheckRemovedNetworkKeys = checkRemovedNetworkKeys

func (s *Service) SetNow(now func() time.Time) { s.now = now }

// NewBareService returns a Service over c without the checks and defaults of
// NewService, so a test can call one accessor against a fake configuration.
func NewBareService(c driver.ConfigService) *Service { return &Service{configService: c} }
