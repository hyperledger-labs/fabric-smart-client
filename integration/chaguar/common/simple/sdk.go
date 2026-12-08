/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package simple provides the Fabric-X topology and SDK of the simple create/approve/query
// flow used by the fabricx simple suite. Its views subpackage also backs the fabricx
// deployment and multiendorsement suites.
package simple

import (
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type SDK struct {
	driver.SDK
}

func NewSDK(registry driver.Registry) *SDK {
	return NewFrom(chaguarsdk.NewSDK(registry))
}

func NewFrom(sdk driver.SDK) *SDK {
	return &SDK{SDK: sdk}
}
