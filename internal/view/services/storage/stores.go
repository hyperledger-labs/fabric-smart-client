/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package storage builds the view platform's stores on the configured persistence.
package storage

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/common"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/multiplexed"
)

// NewAuditInfoStore constructs an AuditInfoStore backed by the persistence configured under
// "fsc.auditinfo.persistence", resolved through d and opened under ctx.
func NewAuditInfoStore(ctx context.Context, cp driver.Config, d multiplexed.Driver) (driver.AuditInfoStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.auditinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewAuditInfo(ctx, name, "default")
}

// NewBindingStore constructs a BindingStore backed by the persistence configured under
// "fsc.binding.persistence", resolved through d and opened under ctx.
func NewBindingStore(ctx context.Context, cp driver.Config, d multiplexed.Driver) (driver.BindingStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.binding.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewBinding(ctx, name, "default")
}

// NewSignerInfoStore constructs a SignerInfoStore backed by the persistence configured under
// "fsc.signerinfo.persistence", resolved through d and opened under ctx.
func NewSignerInfoStore(ctx context.Context, cp driver.Config, d multiplexed.Driver) (driver.SignerInfoStore, error) {
	name, err := common.GetPersistenceName(cp, "fsc.signerinfo.persistence")
	if err != nil {
		return nil, err
	}
	return d.NewSignerInfo(ctx, name, "default")
}
