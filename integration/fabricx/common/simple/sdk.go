/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package simple provides the Fabric-X topology and SDK of the simple create/approve/query
// flow used by the fabricx simple suite. Its views subpackage also backs the fabricx
// deployment and multiendorsement suites.
package simple

import (
	common "github.com/hyperledger-labs/fabric-smart-client/platform/common/sdk/dig"
	fabricx "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

type SDK struct {
	common.SDK
}

func NewSDK(registry services.Registry) *SDK {
	return NewFrom(fabricx.NewSDK(registry))
}

func NewFrom(sdk common.SDK) *SDK {
	return &SDK{SDK: sdk}
}
