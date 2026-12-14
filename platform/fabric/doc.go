/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package fabric is the API views use to work with a Fabric network, and with a
// Chaguar network as well. A view gets the [NetworkService] of a network with
// [GetFabricNetworkService], [GetDefaultFNS] or [GetDefaultChannel], and from it
// the channels, their vault, ledger, delivery, committer and finality, the local
// and channel membership, and the transaction manager.
//
// The types of this package wrap the contracts of platform/fabric/driver, which
// FSC implements for Fabric and for Chaguar. Applications implement the
// extension points FinalityListener, Processor and VerifierProvider of that
// package, and fake the other contracts only in tests.
//
// [NewNetworkService], [NewChannel], [NewTransaction], [NewEnvelope], [NewRWSet]
// and [NewProposalResponse] wrap a driver value, such as a fake in a test.
package fabric
