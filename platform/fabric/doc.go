/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package fabric is the API views use to work with a Fabric network. A view gets
// the NetworkService of a network with GetFabricNetworkService, GetDefaultFNS or
// GetDefaultChannel, and from it the channels, their vault, ledger, delivery,
// committer and finality, the local and channel membership, and the transaction
// manager.
//
// The types of this package wrap the contracts of fabric/driver. FSC implements
// those contracts for Fabric and for Chaguar; code outside FSC implements them
// only as test fakes. NewNetworkService, NewChannel, NewTransaction,
// NewEnvelope, NewRWSet and NewProposalResponse wrap a driver value, such as a
// fake in a test.
package fabric
