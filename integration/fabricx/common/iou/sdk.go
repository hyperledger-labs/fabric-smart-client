/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package iou provides the Fabric-X IOU topology and SDK, built on the views of
// integration/fabric/common/iou and shared by the fabricx iou and configupdate suites.
//
// The Chaguar mixed-version suite (integration/fabricx/mixedversion) runs the SDK at the
// previous release, next to nodes of the current tree. A change to its behaviour, or to
// the input or behaviour of a view it serves, therefore needs a new name, so that nodes of
// both releases still agree.
package iou

import (
	fabricxsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type SDK struct {
	driver.SDK
}

func NewSDK(registry driver.Registry) *SDK {
	return NewFrom(fabricxsdk.NewSDK(registry))
}

func NewFrom(sdk driver.SDK) *SDK {
	return &SDK{SDK: sdk}
}
