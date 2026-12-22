/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"go.uber.org/dig"

	kmsdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id/kms/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// The dig value groups the view module collects as extension points. A module adds a value
// to one in Install by providing the group's Entry type, such as HostProviderEntry for
// HostProvidersGroup, or by providing the value with dig.Group and the group's name.
const (
	// HostProvidersGroup holds the comm host providers, one per fsc.p2p.type (HostProviderEntry).
	HostProvidersGroup = "fsc-host-providers"
	// PolicyCheckersGroup holds the policy checkers of the view service (PolicyCheckerEntry).
	PolicyCheckersGroup = "fsc-view-policy-checkers"
	// ReadinessGatesGroup holds the readiness gates of GET /readyz (ReadinessGateEntry).
	ReadinessGatesGroup = "fsc-readiness-gates"
	// StoreOpenersGroup holds the store openers `node migrate` calls (StoreOpenerEntry).
	StoreOpenersGroup = "fsc-store-openers"
	// DBDriversGroup holds the storage drivers persistences name by type (DBDriverEntry).
	DBDriversGroup = "fsc-db-drivers"
	// KMSDriversGroup holds the KMS drivers fsc.identity.type names (KMSDriverEntry).
	KMSDriversGroup = "fsc-kms-drivers"
)

// DBDriverEntry provides a storage driver into DBDriversGroup. A persistence whose type is
// the driver's name uses it. A name must be unique in the group: two drivers of the same
// name fail the node at startup.
type DBDriverEntry struct {
	dig.Out
	// Driver is the named storage driver to add to the group.
	Driver driver.NamedDriver[driver.Driver] `group:"fsc-db-drivers"`
}

// KMSDriverEntry provides a KMS driver into KMSDriversGroup. The node uses the driver whose
// name fsc.identity.type names, "file" if unset. A name must be unique in the group: two
// drivers of the same name fail the node at startup.
type KMSDriverEntry struct {
	dig.Out
	// Driver is the named KMS driver to add to the group.
	Driver kmsdriver.NamedDriver `group:"fsc-kms-drivers"`
}
