/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type NamedDriver = vdriver.NamedDriver[Driver]

type EndorseTxStore = dbdriver.EndorseTxStore[string]

type MetadataStore = dbdriver.MetadataStore[string, []byte]

type EnvelopeStore = dbdriver.EnvelopeStore[string]

type Driver interface {
	// NewEndorseTx returns a new EndorseTxStore for the passed data source and config
	NewEndorseTx(context.Context, dbdriver.PersistenceName, ...string) (EndorseTxStore, error)
	// NewMetadata returns a new MetadataStore for the passed data source and config
	NewMetadata(context.Context, dbdriver.PersistenceName, ...string) (MetadataStore, error)
	// NewEnvelope returns a new EnvelopeStore for the passed data source and config
	NewEnvelope(context.Context, dbdriver.PersistenceName, ...string) (EnvelopeStore, error)
	// NewVault returns a new VaultStore for the passed data source and config
	NewVault(context.Context, dbdriver.PersistenceName, ...string) (driver.VaultStore, error)
}
