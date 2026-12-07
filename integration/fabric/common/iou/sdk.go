/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package iou provides the IOU (I-Owe-You) topology, SDK and test helpers used by the Fabric
// suites built on the IOU flow. Its views and states subpackages also back the Fabric-X IOU
// suites.
package iou

import (
	sdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	fscsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

type SDK struct {
	fscsdk.SDK
}

func NewSDK(registry driver.Registry) *SDK {
	return &SDK{SDK: sdk.NewSDK(registry)}
}
