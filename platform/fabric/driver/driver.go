/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

// GenericDriver is the name of the Fabric network driver FSC provides, the default of a
// network's fabric.<network>.driver key, or of fabric.driver for the default network
// when it has no section of its own.
const GenericDriver = "generic"

// Driver models the network driver factory
type Driver interface {
	// New returns a new network instance for the passed network and channel (if applicable)
	New(network string, defaultNetwork bool) (FabricNetworkService, error)
}
