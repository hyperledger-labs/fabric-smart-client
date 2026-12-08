/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewStore opens the vault store of the persistence name under ctx; params name its tables.
func NewStore(ctx context.Context, name driver.PersistenceName, d multiplexed.Driver, params ...string) (fdriver.VaultStore, error) {
	return d.NewVault(ctx, name, params...)
}
