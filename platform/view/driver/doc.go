/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver defines the contracts that the view platform shares with the
// platforms built on it: configuration, signers and verifiers, the service
// registry, events, and the contracts of an SDK and of the modules it is built
// from ([SDK], [Module]), and the [NamedDriver] the platforms collect their
// drivers as. The storage contracts, including the persistence types
// store drivers are selected by and the key, value and transaction types, are in
// platform/view/services/storage/driver; the KMS contracts in
// platform/view/services/id/kms/driver; the P2P host contracts in
// platform/view/services/comm/driver.
//
// Code outside FSC may implement the interfaces of this package, so they never gain methods;
// a new capability comes as a new interface. An interface that FSC implements and applications
// only call says so in its doc, and may gain methods in a minor release.
package driver
