/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package vault

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// NewStore opens the vault store of the persistence name under ctx; params name its tables.
func NewStore(ctx context.Context, name vstore.PersistenceName, d multiplexed.Driver, params ...string) (driver.VaultStore, error) {
	return d.NewVault(ctx, name, params...)
}
