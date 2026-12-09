/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk1

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"

// DummySDK is a driver.SDK nwo only names in a generated main; it is never installed.
type DummySDK struct{ driver.SDK }
