/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package simple provides the Fabric-X topology and SDK of the simple create/approve/query
// flow used by the fabricx simple suite. Its views subpackage also backs the fabricx
// deployment and multiendorsement suites.
package simple

import (
	fabricx "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk/dig"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

type SDK struct {
	fscsdk.SDK
}

func NewSDK(registry services.Registry) *SDK {
	return NewFrom(fabricx.NewSDK(registry))
}

func NewFrom(sdk fscsdk.SDK) *SDK {
	return &SDK{SDK: sdk}
}
