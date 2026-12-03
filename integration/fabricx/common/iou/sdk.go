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
