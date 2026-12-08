/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package another

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"

// SDK is a driver.SDK nwo only names in a generated main; it is never installed.
type SDK struct{ driver.SDK }

func NewSDK() *SDK {
	return &SDK{}
}
