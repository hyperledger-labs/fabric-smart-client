/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package driver defines the contracts that the view platform shares with the
// platforms built on it: configuration, signers and verifiers, the service
// registry, events, the KMS driver, the persistence types store drivers are
// selected by, and the contracts of an SDK and of the modules it is built from
// ([SDK], [Module]). The storage contracts, including the key, value and
// transaction types, are in platform/view/services/storage/driver.
package driver

type PersistenceType string

type NamedDriver[D any] struct {
	Name   PersistenceType
	Driver D
}
