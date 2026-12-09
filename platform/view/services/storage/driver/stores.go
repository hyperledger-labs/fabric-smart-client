/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type SignerInfoStore interface {
	FilterExistingSigners(ctx context.Context, ids ...view.Identity) ([]view.Identity, error)
	PutSigner(ctx context.Context, id view.Identity) error
}

// AuditInfoStore stores the audit info of identities. It is write-once:
// PutAuditInfo with the audit info already stored returns nil, and with
// different audit info returns an error wrapping [ErrConflict] and keeps the
// stored value.
type AuditInfoStore interface {
	GetAuditInfo(ctx context.Context, id view.Identity) ([]byte, error)
	PutAuditInfo(ctx context.Context, id view.Identity, info []byte) error
}

type BindingStore interface {
	GetLongTerm(ctx context.Context, ephemeral view.Identity) (view.Identity, error)
	HaveSameBinding(ctx context.Context, this, that view.Identity) (bool, error)
	PutBindings(ctx context.Context, longTerm view.Identity, ephemeral ...view.Identity) error
	ReplaceBinding(ctx context.Context, longTerm, ephemeral view.Identity) error
}
