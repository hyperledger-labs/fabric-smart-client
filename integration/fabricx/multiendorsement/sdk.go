/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package multiendorsement

import (
	fabricx "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

type SDK struct {
	fscsdk.SDK
}

func NewSDK(registry driver.Registry) *SDK {
	return NewFrom(fabricx.NewSDK(registry))
}

func NewFrom(sdk fscsdk.SDK) *SDK {
	return &SDK{SDK: sdk}
}
