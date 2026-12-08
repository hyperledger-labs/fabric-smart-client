/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package chaguar holds the name and the key-version encoding of the Chaguar platform.
package chaguar

import "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/protos"

const (
	// DriverName is the name of the Chaguar driver; its transactions use the format
	// registered under this name. A network configured with driver "fabricx", its
	// deprecated alias, uses this driver too.
	DriverName = protos.Platform
)
